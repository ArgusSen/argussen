#include "ort.h"

#include <dlfcn.h>
#include <malloc.h>
#include <stdio.h>

#include "onnxruntime/onnxruntime_c_api.h"
#include "fast.h"

// The oldest API version that has what is used here. ONNX Runtime keeps old API versions working, so the library can
// be updated without changing this program.
#define API 17

struct model {
  const OrtApi *a;
  OrtEnv *env;
  OrtSession *s;
  OrtMemoryInfo *mem;
  int64_t h, w;
  int rtdetr;
};

static char *text(const OrtApi *a, OrtStatus *st) {
  char *t = strdup(a->GetErrorMessage(st));
  a->ReleaseStatus(st);
  return t;
}

#define TRY(call)                          \
  do {                                     \
    OrtStatus *st_ = (call);               \
    if (st_ && !err) err = text(a, st_);   \
    else if (st_) a->ReleaseStatus(st_);   \
    if (err) goto done;                    \
  } while (0)

// The height and width the model was made for, read from its picture input (always the first).
static char *input_size(model *m) {
  const OrtApi *a = m->a;
  char *err = NULL;
  OrtTypeInfo *ti = NULL;
  const OrtTensorTypeAndShapeInfo *si;
  size_t inputs, nd;
  int64_t d[4];
  TRY(a->SessionGetInputCount(m->s, &inputs));
  m->rtdetr = inputs == 2;  // RT-DETRv2 also wants the picture's size
  TRY(a->SessionGetInputTypeInfo(m->s, 0, &ti));
  TRY(a->CastTypeInfoToTensorInfo(ti, &si));
  if (!si) {
    err = strdup("the model's first input is not a picture");
    goto done;
  }
  TRY(a->GetDimensionsCount(si, &nd));
  if (nd != 4) {
    err = strdup("the model's first input is not a picture");
    goto done;
  }
  TRY(a->GetDimensions(si, d, 4));
  // a model without a fixed size: the size it was trained with
  m->h = d[2] > 0 ? d[2] : (m->rtdetr ? 640 : 384);
  m->w = d[3] > 0 ? d[3] : (m->rtdetr ? 640 : 384);
done:
  if (ti) a->ReleaseTypeInfo(ti);
  return err;
}

char *model_open(const char *lib, const char *path, int threads, int64_t *height, int64_t *width, model **out) {
  void *h = dlopen(lib, RTLD_NOW);
  if (!h) return strdup(dlerror());
  const OrtApiBase *(*base)(void) = (const OrtApiBase *(*)(void))dlsym(h, "OrtGetApiBase");
  if (!base) return strdup(dlerror());
  const OrtApi *a = base()->GetApi(API);
  if (!a) return strdup("this ONNX Runtime is too old");

  char *err = NULL;
  OrtSessionOptions *o = NULL;
  model *m = calloc(1, sizeof *m);
  m->a = a;
  TRY(a->CreateEnv(ORT_LOGGING_LEVEL_ERROR, "argussen", &m->env));
  TRY(a->DisableTelemetryEvents(m->env));
  TRY(a->CreateSessionOptions(&o));
  TRY(a->SetIntraOpNumThreads(o, threads));
  // no busy-waiting between pictures: at one picture a second it used 2.4 times the CPU of the detection itself
  TRY(a->AddSessionConfigEntry(o, "session.intra_op.allow_spinning", "0"));
  TRY(fast_register(a, o));
  TRY(a->CreateSession(m->env, path, o, &m->s));
  malloc_trim(0);  // what was only needed while loading (about 15 MB)
  TRY(a->CreateCpuMemoryInfo(OrtArenaAllocator, OrtMemTypeDefault, &m->mem));
  err = input_size(m);
done:
  if (o) a->ReleaseSessionOptions(o);
  // on an error the program stops, so m is not cleaned up
  *height = m->h;
  *width = m->w;
  *out = m;
  return err;
}

// The shape of an output, checked: 1 × n [× last]
static char *shape(const OrtApi *a, OrtValue *v, ONNXTensorElementDataType want, size_t dims, int64_t *n, int64_t *last) {
  char *err = NULL;
  OrtTensorTypeAndShapeInfo *si = NULL;
  ONNXTensorElementDataType t;
  size_t nd;
  int64_t d[3] = {0, 0, 1};
  TRY(a->GetTensorTypeAndShape(v, &si));
  TRY(a->GetTensorElementType(si, &t));
  TRY(a->GetDimensionsCount(si, &nd));
  if (t != want || nd != dims) {
    err = strdup("the model's output has an unknown form");
    goto done;
  }
  TRY(a->GetDimensions(si, d, nd));
  *n = d[1];
  *last = d[2];
done:
  if (si) a->ReleaseTensorTypeAndShapeInfo(si);
  return err;
}

char *model_run(model *m, float *in, result *r) {
  static const char *in_rf[] = {"input"}, *in_rt[] = {"images", "orig_target_sizes"};
  static const char *out_rf[] = {"dets", "labels"}, *out_rt[] = {"boxes", "scores", "labels"};
  const OrtApi *a = m->a;
  char *err = NULL;
  int64_t dims[] = {1, 3, m->h, m->w}, size[] = {m->h, m->w}, size_dims[] = {1, 2};
  OrtValue *v[2] = {NULL, NULL};
  OrtValue **o = (OrtValue **)r->values;
  int nout = m->rtdetr ? 3 : 2;
  int64_t n[3], last[3];

  TRY(a->CreateTensorWithDataAsOrtValue(m->mem, in, 3 * m->h * m->w * sizeof(float), dims, 4,
                                        ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &v[0]));
  if (m->rtdetr)
    TRY(a->CreateTensorWithDataAsOrtValue(m->mem, size, sizeof size, size_dims, 2,
                                          ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64, &v[1]));
  TRY(a->Run(m->s, NULL, m->rtdetr ? in_rt : in_rf, (const OrtValue *const *)v, m->rtdetr ? 2 : 1,
             m->rtdetr ? out_rt : out_rf, nout, o));
  for (int i = 0; i < nout; i++) {
    ONNXTensorElementDataType t = i == 2 ? ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64 : ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT;
    if ((err = shape(a, o[i], t, i == 0 || !m->rtdetr ? 3 : 2, &n[i], &last[i]))) goto done;
    if (n[i] != n[0]) err = strdup("the model's outputs do not belong together");
    if (err) goto done;
  }
  if (last[0] != 4) {
    err = strdup("the model's boxes have an unknown form");
    goto done;
  }
  TRY(a->GetTensorMutableData(o[0], (void **)&r->boxes));
  TRY(a->GetTensorMutableData(o[1], (void **)&r->scores));
  if (m->rtdetr) TRY(a->GetTensorMutableData(o[2], (void **)&r->labels));
  r->n = n[0];
  r->classes = last[1];
done:
  for (int i = 0; i < 2; i++)
    if (v[i]) a->ReleaseValue(v[i]);
  return err;
}

void result_free(model *m, result *r) {
  for (int i = 0; i < 3; i++)
    if (r->values[i]) m->a->ReleaseValue((OrtValue *)r->values[i]);
}
