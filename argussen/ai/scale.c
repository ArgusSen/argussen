#include "scale.h"

#include <string.h>

// The compiler makes the SIMD code itself (NEON on ARM64). On a PC it also makes a version for AVX2, chosen at start.
#ifdef __x86_64__
#define FAST __attribute__((target_clones("arch=x86-64-v3", "default")))
#else
#define FAST
#endif

FAST void stretch(const uint8_t *src, size_t stride, int sw, const int32_t *first_x, const float *weight_x, int taps_x,
                  const int32_t *first_y, const float *weight_y, int taps_y, float *restrict line, float *restrict dst,
                  int w, int h) {
  for (int y = 0; y < h; y++) {
    memset(line, 0, sw * sizeof *line);
    for (int k = 0; k < taps_y; k++) {
      const uint8_t *restrict row = src + (first_y[y] + k) * stride;
      float v = weight_y[y * taps_y + k];
      if (v == 0) continue;
      for (int x = 0; x < sw; x++) line[x] += v * row[x];
    }
    float *restrict out = dst + (size_t)y * w;
    for (int x = 0; x < w; x++) {
      const float *px = line + first_x[x], *wt = weight_x + x * taps_x;
      float sum = 0;
      for (int k = 0; k < taps_x; k++) sum += wt[k] * px[k];
      out[x] = sum;
    }
  }
}

static inline float unit(float v) {
  v /= 255;
  v = v < 0 ? 0 : v;
  return v > 1 ? 1 : v;
}

FAST void to_rgb(float *restrict y_r, float *restrict cb_g, float *restrict cr_b, size_t n) {
  for (size_t i = 0; i < n; i++) {
    float y = y_r[i], cb = cb_g[i] - 128, cr = cr_b[i] - 128;
    y_r[i] = unit(y + 1.402f * cr);
    cb_g[i] = unit(y - 0.344136f * cb - 0.714136f * cr);
    cr_b[i] = unit(y + 1.772f * cb);
  }
}
