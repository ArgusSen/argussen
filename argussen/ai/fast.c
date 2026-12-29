#include "fast.h"

#include <math.h>
#include <stdlib.h>
#include <string.h>

enum { DIM = 384, HEADS = 6, HDIM = DIM / HEADS, TILE = 24, MAXIN = 2048, MAXTOK = 4096 };
#define ROOT 0.125f  // 1/√HDIM
static const float GELU[] = {0.17594952f, -0.084309788f, 0.055941607f, -0.037049314f, 0.022506892f, -0.011747483f, 0.0061327376f, -0.0038580711f, 0.0014293346f};

// A matrix with 8-bit weights: for each 16 outputs, for each 4 inputs, 16×4 weights.
typedef struct {
  int in, out;
  const int8_t *w;
  const float *scale, *bias;  // per output
  const int32_t *sum;         // of the weights, per output
} mat;

typedef struct {
  const float *gamma1, *beta1, *gamma2, *beta2;
  mat qkv, out, fc1, fc2;
} layer;

// One head's queries, keys and values as 8 bits, each token with its own scale. room: the tokens rounded up to 16.
typedef struct {
  int room;
  uint8_t *q;
  int8_t *k, *v;
  float *qstep, *qlow, *kstep, *vstep;
  int32_t *ksum;
} head;

typedef struct {
  const layer *l;
  const float *x;
  float *y, *mid;   // all tokens × DIM: what comes out, and what the attention gave
  int tokens, all;  // in one window, in all windows
  head *heads;      // windows × HEADS
} job;

typedef struct {
  mat m;
  const float *x;
  float *y;
  int rows, side;  // side: of the picture, when each point's neighbours belong to the input
} linear_job;

typedef struct {
  void (*qkv)(const job *, int first, int n), (*attend)(const job *, int head), (*rest)(const job *, int first, int n),
      (*linear)(const linear_job *, int first, int n);
} kind;

typedef float vecf __attribute__((vector_size(32)));
typedef int32_t veci32 __attribute__((vector_size(32)));
typedef float anywhere __attribute__((vector_size(32), aligned(4), may_alias));  // 8 numbers in memory

#define splat(x) ((vecf){0} + (float)(x))
#define loadf(p) ((vecf) * (const anywhere *)(p))
#define storef(p, v) (*(anywhere *)(p) = (v))
#define vmin FN(vmin)
#define vmax FN(vmax)
#define load FN(load)
#define four FN(four)
#define dot FN(dot)
#define INLINE static inline __attribute__((always_inline))

#define PLAIN_MIN_MAX /* the compiler finds the right instructions */                              \
  INLINE vecf vmin(vecf a, vecf b) { veci32 m = a < b; return (vecf)(((veci32)a & m) | ((veci32)b & ~m)); } \
  INLINE vecf vmax(vecf a, vecf b) { veci32 m = a > b; return (vecf)(((veci32)a & m) | ((veci32)b & ~m)); }

#ifdef __x86_64__
#include <immintrin.h>
#define ZERO 0
#define AVX_HELPERS                                                                          \
  INLINE vecf vmin(vecf a, vecf b) { return _mm256_min_ps(a, b); }                           \
  INLINE vecf vmax(vecf a, vecf b) { return _mm256_max_ps(a, b); }                           \
  INLINE __m256i load(const int8_t *p) { return _mm256_loadu_si256((const __m256i *)p); }    \
  INLINE __m256i four(const uint8_t *p) { int32_t v; memcpy(&v, p, 4); return _mm256_set1_epi32(v); }
#define veci __m256i

#pragma GCC push_options
#pragma GCC target("avx2,fma,avxvnni")
#define FN(x) vnni_##x
AVX_HELPERS
#define TOP 255
INLINE __m256i dot(__m256i s, __m256i a, __m256i w) { return _mm256_dpbusd_avx_epi32(s, a, w); }
#include "fast_kernel.h"
#undef TOP
#undef FN
#pragma GCC pop_options

#pragma GCC push_options
#pragma GCC target("avx2,fma")
#define FN(x) avx2_##x
AVX_HELPERS
#define TOP 127  // so that two products of 127·127 fit in 16 bits
INLINE __m256i dot(__m256i s, __m256i a, __m256i w) {
  return _mm256_add_epi32(s, _mm256_madd_epi16(_mm256_maddubs_epi16(a, w), _mm256_set1_epi16(1)));
}
#include "fast_kernel.h"
#undef TOP
#undef FN
#pragma GCC pop_options
#undef veci

typedef struct { __m128i v[2]; } pair;
#define veci pair
#pragma GCC push_options
#pragma GCC target("sse4.1")
#define FN(x) sse4_##x
PLAIN_MIN_MAX
INLINE pair load(const int8_t *p) {
  return (pair){{_mm_loadu_si128((const __m128i *)p), _mm_loadu_si128((const __m128i *)(p + 16))}};
}
INLINE pair four(const uint8_t *p) { int32_t v; memcpy(&v, p, 4); return (pair){{_mm_set1_epi32(v), _mm_set1_epi32(v)}}; }
#define TOP 127
INLINE pair dot(pair s, pair a, pair w) {
  for (int i = 0; i < 2; i++)
    s.v[i] = _mm_add_epi32(s.v[i], _mm_madd_epi16(_mm_maddubs_epi16(a.v[i], w.v[i]), _mm_set1_epi16(1)));
  return s;
}
#include "fast_kernel.h"
#undef TOP
#undef FN
#pragma GCC pop_options

#elif defined __aarch64__
#include <arm_neon.h>
#include <sys/auxv.h>
#define ZERO 128  // this processor multiplies signed bytes with signed bytes
typedef union { int32x4_t s[2]; int8x16_t b[2]; } pair;
#define veci pair
#define NEON_HELPERS                                                                         \
  PLAIN_MIN_MAX                                                                              \
  INLINE pair load(const int8_t *p) { pair v; v.b[0] = vld1q_s8(p); v.b[1] = vld1q_s8(p + 16); return v; } \
  INLINE pair four(const uint8_t *p) {                                                       \
    int32_t x; memcpy(&x, p, 4);                                                             \
    pair v; v.s[0] = v.s[1] = vdupq_n_s32(x ^ (int32_t)0x80808080); return v;                \
  }

#pragma GCC push_options
#pragma GCC target("arch=armv8.2-a+dotprod")
#define FN(x) dotprod_##x
NEON_HELPERS
#define TOP 255
INLINE pair dot(pair s, pair a, pair w) {
  for (int i = 0; i < 2; i++) s.s[i] = vdotq_s32(s.s[i], a.b[i], w.b[i]);
  return s;
}
#include "fast_kernel.h"
#undef TOP
#undef FN
#pragma GCC pop_options

#define FN(x) neon_##x
NEON_HELPERS
#define TOP 255
INLINE pair dot(pair s, pair a, pair w) {  // two products of at most 128·127 fit in 16 bits
  for (int i = 0; i < 2; i++)
    s.s[i] = vpadalq_s16(s.s[i], vpaddq_s16(vmull_s8(vget_low_s8(a.b[i]), vget_low_s8(w.b[i])),
                                            vmull_high_s8(a.b[i], w.b[i])));
  return s;
}
#include "fast_kernel.h"
#undef TOP
#undef FN
#endif

// The kinds this program has, the fastest first.
#ifdef __x86_64__
static int have_sse4(void) { return __builtin_cpu_supports("sse4.1"); }
static int have_avx2(void) { return __builtin_cpu_supports("avx2") && __builtin_cpu_supports("fma"); }
static int have_vnni(void) { return have_avx2() && __builtin_cpu_supports("avxvnni"); }
#elif defined __aarch64__
static int have_neon(void) { return 1; }
static int have_dotprod(void) { return (getauxval(AT_HWCAP) & HWCAP_ASIMDDP) != 0; }
#endif
static const struct {
  const kind *k;
  int (*have)(void);
} kinds[] = {
#ifdef __x86_64__
    {&vnni_kind, have_vnni}, {&avx2_kind, have_avx2}, {&sse4_kind, have_sse4},
#elif defined __aarch64__
    {&dotprod_kind, have_dotprod}, {&neon_kind, have_neon},
#endif
};
enum { KINDS = sizeof kinds / sizeof *kinds };

static const kind *cpu;  // this computer's

// ---- the operations as ONNX Runtime sees them

// The inputs, one letter each (f float, b int8, i int32). A matrix is weights, scale, offset and sum.
#define MATRIX "bffi"
#define NORM "ff"
typedef struct {
  OrtCustomOp op;
  const char *name, *inputs, *attribute;
} operation;

static const OrtApi *api;
static OrtMemoryInfo *memory;

#define TRY(call)            \
  do {                       \
    OrtStatus *st_ = (call); \
    if (st_) return st_;     \
  } while (0)

static OrtStatus *bad(const char *text) { return api->CreateStatus(ORT_INVALID_ARGUMENT, text); }

// Input i and, if dims is given, its shape, which must have nd dimensions.
static OrtStatus *get(OrtKernelContext *c, size_t i, const void **data, int64_t *dims, size_t nd) {
  const OrtValue *v;
  OrtTensorTypeAndShapeInfo *si;
  size_t have = 0;
  TRY(api->KernelContext_GetInput(c, i, &v));
  TRY(api->GetTensorMutableData((OrtValue *)v, (void **)data));
  if (!dims) return NULL;
  TRY(api->GetTensorTypeAndShape(v, &si));
  OrtStatus *st = api->GetDimensionsCount(si, &have);
  if (!st) st = have == nd ? api->GetDimensions(si, dims, nd) : bad("an input has an unknown form");
  api->ReleaseTensorTypeAndShapeInfo(si);
  return st;
}

// The matrix that begins at input i, with its size read from the weights and the offset.
static OrtStatus *get_matrix(OrtKernelContext *c, size_t i, int in, mat *m) {
  int64_t w[4], out;
  TRY(get(c, i, (const void **)&m->w, w, 4));
  TRY(get(c, i + 1, (const void **)&m->scale, NULL, 0));
  TRY(get(c, i + 2, (const void **)&m->bias, NULL, 0));
  TRY(get(c, i + 3, (const void **)&m->sum, &out, 1));
  m->in = (int)w[1] * 4;
  m->out = (int)w[0] * 16;
  return m->in != in || in > MAXIN || out != m->out ? bad("a matrix has an unknown form") : NULL;
}

static OrtStatus *get_output(OrtKernelContext *c, const int64_t *dims, size_t nd, float **y) {
  OrtValue *out;
  TRY(api->KernelContext_GetOutput(c, 0, dims, nd, &out));
  return api->GetTensorMutableData(out, (void **)y);
}

static int tile(int rows, int first) { return rows - first < TILE ? rows - first : TILE; }

static void do_qkv(void *p, size_t i) { cpu->qkv(p, (int)i * TILE, tile(((job *)p)->all, (int)i * TILE)); }
static void do_attend(void *p, size_t i) { cpu->attend(p, (int)i); }
static void do_rest(void *p, size_t i) { cpu->rest(p, (int)i * TILE, tile(((job *)p)->all, (int)i * TILE)); }

// How much memory a head needs, and a head in such memory (which must be 0: what is after the last token is read too).
static size_t head_size(int tokens) { return (size_t)((tokens + 15) / 16 * 16) * (3 * HDIM + 5 * 4); }
static head make_head(int tokens, char *memory) {
  int room = (tokens + 15) / 16 * 16;
  float *f = (float *)memory;
  int8_t *b = (int8_t *)(f + 5 * room);
  return (head){room, (uint8_t *)b, b + room * HDIM, b + 2 * room * HDIM,
                f, f + room, f + 2 * room, f + 3 * room, (int32_t *)(f + 4 * room)};
}

// Inputs: x (tokens × 384, window after window; only tokens in the same window attend to each other), norm, matrix (to
// queries, keys and values), matrix, norm, matrix, matrix. Output: the tokens after the layer.
static OrtStatus *vit_layer(void *windows, OrtKernelContext *c) {
  const int wins = (int)*(int64_t *)windows;
  layer l;
  job j = {.l = &l};
  int64_t dims[2];
  TRY(get(c, 0, (const void **)&j.x, dims, 2));
  if (wins < 1 || dims[1] != DIM || dims[0] < wins || dims[0] % wins || dims[0] > MAXTOK)
    return bad("VitLayer: the tokens have an unknown form");
  TRY(get(c, 1, (const void **)&l.gamma1, NULL, 0));
  TRY(get(c, 2, (const void **)&l.beta1, NULL, 0));
  TRY(get_matrix(c, 3, DIM, &l.qkv));
  TRY(get_matrix(c, 7, DIM, &l.out));
  TRY(get(c, 11, (const void **)&l.gamma2, NULL, 0));
  TRY(get(c, 12, (const void **)&l.beta2, NULL, 0));
  TRY(get_matrix(c, 13, DIM, &l.fc1));
  TRY(get_matrix(c, 17, 4 * DIM, &l.fc2));
  if (l.qkv.out != 3 * DIM || l.out.out != DIM || l.fc1.out != 4 * DIM || l.fc2.out != DIM)
    return bad("VitLayer: a matrix has an unknown form");
  TRY(get_output(c, dims, 2, &j.y));
  j.all = (int)dims[0];
  j.tokens = j.all / wins;

  const int n = HEADS * wins, tiles = (j.all + TILE - 1) / TILE;
  const size_t each = head_size(j.tokens);
  OrtAllocator *al;
  TRY(api->KernelContext_GetAllocator(c, memory, &al));
  char *work = al->Alloc(al, n * each + (size_t)j.all * DIM * 4);
  if (!work) {
    api->ReleaseAllocator(al);
    return api->CreateStatus(ORT_FAIL, "VitLayer: no memory");
  }
  memset(work, 0, n * each);
  head heads[n];
  for (int i = 0; i < n; i++) heads[i] = make_head(j.tokens, work + i * each);
  j.heads = heads;
  j.mid = (float *)(work + n * each);
  OrtStatus *st = api->KernelContext_ParallelFor(c, do_qkv, tiles, 0, &j);
  if (!st) st = api->KernelContext_ParallelFor(c, do_attend, n, 0, &j);
  if (!st) st = api->KernelContext_ParallelFor(c, do_rest, tiles, 0, &j);
  al->Free(al, work);
  api->ReleaseAllocator(al);
  return st;
}

static void do_linear(void *p, size_t i) {
  cpu->linear(p, (int)i * TILE, tile(((linear_job *)p)->rows, (int)i * TILE));
}

// Inputs: x (rows × width), matrix. With "side", x is side·side points and the matrix is a 3×3 convolution.
static OrtStatus *matmul8(void *side, OrtKernelContext *c) {
  linear_job j = {.side = (int)*(int64_t *)side};
  int64_t dims[2], out;
  TRY(get(c, 0, (const void **)&j.x, dims, 2));
  if (j.side && dims[0] != (int64_t)j.side * j.side) return bad("MatMul8: the picture has an unknown form");
  TRY(get_matrix(c, 1, (int)dims[1] * (j.side ? 9 : 1), &j.m));
  TRY(get(c, 3, (const void **)&j.m.bias, &out, 1));  // the offsets tell how many outputs are real
  if (out > j.m.out || out <= j.m.out - 16) return bad("MatMul8: the offsets have an unknown form");
  TRY(get_output(c, (int64_t[]){dims[0], out}, 2, &j.y));
  j.rows = (int)dims[0];
  j.m.out = (int)out;
  return api->KernelContext_ParallelFor(c, do_linear, (j.rows + TILE - 1) / TILE, 0, &j);
}

static OrtStatus *create(const OrtCustomOp *op, const OrtApi *a, const OrtKernelInfo *info, void **out) {
  if (!cpu) return bad("this model needs a processor with SSE4.1");
  int64_t v;
  TRY(a->KernelInfoGetAttribute_int64(info, ((const operation *)op)->attribute, &v));
  if (v < 0 || v > 1024) return bad("an attribute is out of range");
  int64_t *p = malloc(sizeof *p);
  *p = v;
  *out = p;
  return NULL;
}
static void destroy(void *k) { free(k); }
static const char *name(const OrtCustomOp *op) { return ((const operation *)op)->name; }
static const char *provider(const OrtCustomOp *op) { return "CPUExecutionProvider"; }
static size_t inputs(const OrtCustomOp *op) { return strlen(((const operation *)op)->inputs); }
static size_t outputs(const OrtCustomOp *op) { return 1; }
static ONNXTensorElementDataType input(const OrtCustomOp *op, size_t i) {
  switch (((const operation *)op)->inputs[i]) {
    case 'b': return ONNX_TENSOR_ELEMENT_DATA_TYPE_INT8;
    case 'i': return ONNX_TENSOR_ELEMENT_DATA_TYPE_INT32;
  }
  return ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT;
}
static ONNXTensorElementDataType output(const OrtCustomOp *op, size_t i) { return ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT; }
static OrtMemType place(const OrtCustomOp *op, size_t i) { return OrtMemTypeDefault; }
static OrtCustomOpInputOutputCharacteristic required(const OrtCustomOp *op, size_t i) { return INPUT_OUTPUT_REQUIRED; }

OrtStatus *fast_register(const OrtApi *a, OrtSessionOptions *o) {
#define COMMON                                                                                                     \
  .version = 17, .CreateKernelV2 = create, .KernelDestroy = destroy, .GetName = name,                              \
  .GetExecutionProviderType = provider, .GetInputTypeCount = inputs, .GetInputType = input,                        \
  .GetInputMemoryType = place, .GetInputCharacteristic = required, .GetOutputTypeCount = outputs,                  \
  .GetOutputType = output, .GetOutputCharacteristic = required
  static const operation ops[] = {
      {{COMMON, .KernelComputeV2 = vit_layer}, "VitLayer", "f" NORM MATRIX MATRIX NORM MATRIX MATRIX, "windows"},
      {{COMMON, .KernelComputeV2 = matmul8}, "MatMul8", "f" MATRIX, "side"}};
  OrtCustomOpDomain *d;
  api = a;
  for (int i = KINDS; i-- > 0;)
    if (kinds[i].have()) cpu = kinds[i].k;
  TRY(a->CreateCpuMemoryInfo(OrtArenaAllocator, OrtMemTypeDefault, &memory));
  TRY(a->CreateCustomOpDomain("argussen", &d));
  for (int i = 0; i < 2; i++) TRY(a->CustomOpDomain_Add(d, &ops[i].op));
  return a->AddCustomOpDomain(o, d);
}

#include "fast_check.h"
