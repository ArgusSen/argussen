// For the test: the same calculation done plainly, on random numbers. Returns how far kind k is from it (the largest
// difference as a part of the largest number), or −1 when this processor does not have that kind.
#define CHECK_TOKENS 145
double fast_check(int k, int attention) {
  if (k >= KINDS || !kinds[k].have()) return -1;
  const kind *cpu = kinds[k].k;
  static float x[CHECK_TOKENS * DIM], y[CHECK_TOKENS * DIM], w[DIM * DIM];
  static float mid[CHECK_TOKENS * DIM], qkv[3][CHECK_TOKENS * DIM];
  static int8_t w8[3 * DIM * DIM];
  static float scale3[3 * DIM], bias3[3 * DIM], one[DIM], none[DIM];
  static int32_t sum[3 * DIM];
  unsigned seed = 1;
#define RANDOM ((float)((seed = seed * 1103515245 + 12345) >> 16 & 1023) / 512 - 1)
  const int n = CHECK_TOKENS;
  for (int i = 0; i < n * DIM; i++) x[i] = RANDOM * (1 + i % 7) + 0.2f;
  // three matrices next to each other: for the first check only the first is used
  for (int c = 0; c < 3 * DIM; c++) {
    scale3[c] = 0.0005f * (1 + c % 3), bias3[c] = RANDOM, sum[c] = 0;
    for (int i = 0; i < DIM; i++) {
      int8_t v = (int8_t)(RANDOM * 127);
      w8[c / 16 * 16 * DIM + i / 4 * 64 + c % 16 * 4 + i % 4] = v;
      sum[c] += v;
      if (c < DIM) w[i * DIM + c] = v * scale3[c];
    }
  }
  layer l = {.gamma1 = one, .beta1 = none, .qkv = {DIM, 3 * DIM, w8, scale3, bias3, sum}};
  for (int i = 0; i < DIM; i++) one[i] = 1;
  float far = 0, top = 0;
  if (!attention) {
    float *offsets = memcpy(malloc((DIM - 5) * 4), bias3, (DIM - 5) * 4);  // not one more than needed, for go test -asan
    linear_job j = {.m = {DIM, DIM - 5, w8, scale3, offsets, sum}, .x = x, .y = y, .rows = n};
    for (int f = 0; f < n; f += TILE) cpu->linear(&j, f, tile(n, f));
    for (int r = 0; r < n; r++)
      for (int c = 0; c < j.m.out; c++) {
        float s = bias3[c];
        for (int i = 0; i < DIM; i++) s += x[r * DIM + i] * w[i * DIM + c];
        far = fmaxf(far, fabsf(s - y[r * j.m.out + c])), top = fmaxf(top, fabsf(s));
      }
    free(offsets);
    return far / top;
  }
  char *work = calloc(HEADS, head_size(n));
  head heads[HEADS];
  for (int h = 0; h < HEADS; h++) heads[h] = make_head(n, work + h * head_size(n));
  job g = {.l = &l, .x = x, .mid = mid, .tokens = n, .all = n, .heads = heads};
  for (int f = 0; f < n; f += TILE) cpu->qkv(&g, f, tile(n, f));
  for (int h = 0; h < HEADS; h++) cpu->attend(&g, h);
  free(work);
  for (int r = 0; r < n; r++) {
    float a = 0, b = 0;
    for (int i = 0; i < DIM; i++) a += x[r * DIM + i] / DIM;
    for (int i = 0; i < DIM; i++) b += (x[r * DIM + i] - a) * (x[r * DIM + i] - a) / DIM;
    for (int c = 0; c < 3 * DIM; c++) {
      float s = bias3[c];
      for (int i = 0; i < DIM; i++)
        s += (x[r * DIM + i] - a) / sqrtf(b) * w8[c / 16 * 16 * DIM + i / 4 * 64 + c % 16 * 4 + i % 4] * scale3[c];
      qkv[c / DIM][r * DIM + c % DIM] = s;
    }
  }
  for (int h = 0; h < DIM; h += HDIM)
    for (int r = 0; r < n; r++) {
      float e[CHECK_TOKENS], m = -1e9f, total = 0;
      for (int i = 0; i < n; i++) {
        e[i] = 0;
        for (int d = h; d < h + HDIM; d++) e[i] += qkv[0][r * DIM + d] * qkv[1][i * DIM + d] * ROOT;
        m = fmaxf(m, e[i]);
      }
      for (int i = 0; i < n; i++) total += e[i] = expf(e[i] - m);
      for (int d = h; d < h + HDIM; d++) {
        float s = 0;
        for (int i = 0; i < n; i++) s += e[i] / total * qkv[2][i * DIM + d];
        far = fmaxf(far, fabsf(s - mid[r * DIM + d])), top = fmaxf(top, fabsf(s));
      }
    }
  return far / top;
}
