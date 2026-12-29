#include "gpu.h"

#include <dlfcn.h>
#include <malloc.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// Only these few functions of openvino/c are used; they have been the same since 2023.
typedef struct {
  int64_t rank;
  int64_t *dims;
} shape_t;

static struct {
  int (*core_create)(void **core);
  int (*core_get_property)(const void *core, const char *device, const char *key, char **value);
  int (*core_read_model)(const void *core, const char *xml, const char *bin, void **model);
  int (*core_compile_model)(const void *core, const void *model, const char *device, size_t properties, void **compiled, ...);
  int (*compiled_model_create_infer_request)(const void *compiled, void **request);
  int (*infer_request_get_input_tensor_by_index)(const void *request, size_t i, void **tensor);
  int (*infer_request_get_output_tensor_by_index)(const void *request, size_t i, void **tensor);
  int (*infer_request_infer)(void *request);
  int (*tensor_get_shape)(const void *tensor, shape_t *shape);
  int (*tensor_get_element_type)(const void *tensor, int *type);
  int (*tensor_data)(const void *tensor, void **data);
  int (*shape_free)(shape_t *shape);
  void (*model_free)(void *model);
  const char *(*get_last_err_msg)(void);
} ov;
enum { F32 = 4 };

struct gpu {
  void *request;
  float *in;
  size_t size;
  result out;
};

#define TRY(what, call)                                                                        \
  do {                                                                                         \
    if ((call) != 0) {                                                                         \
      const char *why = ov.get_last_err_msg();                                                 \
      if (asprintf(&err, "%s: %.300s", what, why && *why ? why : "unknown error") < 0) abort(); \
      goto done;                                                                               \
    }                                                                                          \
  } while (0)

static char *load(const char *dir) {
  char path[4096];
  snprintf(path, sizeof path, "%s/libopenvino_c.so", dir);
  void *h = dlopen(path, RTLD_NOW);
  if (!h) return strdup(dlerror());
#define GET(name) \
  if (!(*(void **)&ov.name = dlsym(h, "ov_" #name))) return strdup("OpenVINO lacks ov_" #name)
  GET(core_create);
  GET(core_get_property);
  GET(core_read_model);
  GET(core_compile_model);
  GET(compiled_model_create_infer_request);
  GET(infer_request_get_input_tensor_by_index);
  GET(infer_request_get_output_tensor_by_index);
  GET(infer_request_infer);
  GET(tensor_get_shape);
  GET(tensor_get_element_type);
  GET(tensor_data);
  GET(shape_free);
  GET(model_free);
  GET(get_last_err_msg);
  return NULL;
}

// A tensor's numbers and its last three dimensions, which must be floats and 1 × …
static char *look(void *tensor, float **data, int64_t d[3], int64_t rank) {
  char *err = NULL;
  shape_t s = {0, NULL};
  int type;
  TRY("shape", ov.tensor_get_shape(tensor, &s));
  TRY("type", ov.tensor_get_element_type(tensor, &type));
  if (type != F32 || s.rank != rank || s.dims[0] != 1) {
    err = strdup("the model for the graphics chip has an unknown form");
    goto done;
  }
  memcpy(d, s.dims + rank - 3, 3 * sizeof *d);
  TRY("data", ov.tensor_data(tensor, (void **)data));
done:
  if (s.dims) ov.shape_free(&s);
  return err;
}

char *gpu_open(const char *dir, int64_t *height, int64_t *width, char **name, gpu **out) {
  char *err = load(dir), xml[4096], cache[4096];
  if (err) return err;
  void *core, *model, *compiled, *t;
  gpu *g = calloc(1, sizeof *g);
  int64_t d[3];
  snprintf(xml, sizeof xml, "%s/model.xml", dir);
  snprintf(cache, sizeof cache, "%s/cache", dir);
  TRY("OpenVINO", ov.core_create(&core));
  TRY("no graphics chip that can be used", ov.core_get_property(core, "GPU", "FULL_DEVICE_NAME", name));
  TRY("the model", ov.core_read_model(core, xml, NULL, &model));
  // QUEUE_THROTTLE LOW: the driver sleeps while the chip works; otherwise it spins, and uses as much CPU as the chip saves.
  // CACHE_DIR: the model made ready for this chip – the first time takes 5–10 s and 450 MB, later starts 0.2 s.
  TRY("the graphics chip", ov.core_compile_model(core, model, "GPU", 6, &compiled, "PERFORMANCE_HINT", "LATENCY",
                                                 "GPU_QUEUE_THROTTLE", "LOW", "CACHE_DIR", cache));
  ov.model_free(model);
  TRY("the graphics chip", ov.compiled_model_create_infer_request(compiled, &g->request));
  TRY("input", ov.infer_request_get_input_tensor_by_index(g->request, 0, &t));
  if ((err = look(t, &g->in, d, 4))) goto done;
  *height = d[1];
  *width = d[2];
  g->size = 3 * d[1] * d[2] * sizeof(float);
  malloc_trim(0);
  *out = g;
done: // on an error the processor is used, and what was opened stays until the program ends
  return err;
}

char *gpu_run(gpu *g, const float *in, result *r) {
  char *err = NULL;
  memset(r, 0, sizeof *r);
  memcpy(g->in, in, g->size);
  TRY("the graphics chip", ov.infer_request_infer(g->request));
  int64_t n[2] = {0, 0};
  for (int i = 0; i < 2; i++) {
    void *t;
    float *data;
    int64_t d[3];
    TRY("output", ov.infer_request_get_output_tensor_by_index(g->request, i, &t));
    if ((err = look(t, &data, d, 3))) goto done;
    if (d[2] == 4) {
      r->boxes = data;
      n[0] = d[1];
    } else {
      r->scores = data;
      n[1] = d[1];
      r->classes = d[2];
    }
  }
  if (!r->boxes || !r->scores || n[0] != n[1]) err = strdup("the model's outputs do not belong together");
  r->n = n[0];
done:
  return err;
}
