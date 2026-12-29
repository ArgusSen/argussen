// The calculations, for one kind of CPU. fast.c includes this once per kind, with:
//   FN(name)          the function's name for this kind
//   DOT               the instruction that multiplies 4 bytes with 4 bytes and adds them up:
//   dot(sum, a, w)    sum[8] += four products each; a is 0–TOP minus ZERO, w is −127…127
// All else is plain C that the compiler turns into vector instructions.

// kernel: out[r][0…15] = Σ over 4·groups inputs of (a[r] − ZERO)·w, for 6 rows at once (or fewer: the last is done again).
static void FN(kernel)(const uint8_t *a, size_t stride, int rows, const int8_t *w, int groups, int32_t (*out)[16]) {
#define ROWS(DO) DO(0) DO(1) DO(2) DO(3) DO(4) DO(5)
#define START(r) \
  const uint8_t *a##r = a + (r < rows ? r : rows - 1) * stride; \
  veci s##r = {0}, t##r = {0};
#define STEP(r)              \
  v = four(a##r + 4 * g);    \
  s##r = dot(s##r, v, w0);   \
  t##r = dot(t##r, v, w1);
#define STORE(r) \
  __builtin_memcpy(out[r], &s##r, 32); \
  __builtin_memcpy(out[r] + 8, &t##r, 32);
  ROWS(START)
  for (int g = 0; g < groups; g++, w += 64) {
    veci w0 = load(w), w1 = load(w + 32), v;
    ROWS(STEP)
  }
  ROWS(STORE)
#undef ROWS
#undef START
#undef STEP
#undef STORE
}

// quantize: q = (x − lo)/step as 0–TOP; returns the step.
static float FN(quantize)(const float *x, int n, uint8_t *q, float *low) {
  vecf lo = {0}, hi = {0};
  for (int i = 0; i < n; i += 8) {
    vecf v = loadf(x + i);
    lo = vmin(lo, v);
    hi = vmax(hi, v);
  }
  float l = 0, h = 0;
  for (int i = 0; i < 8; i++) l = l < lo[i] ? l : lo[i], h = h > hi[i] ? h : hi[i];
  float step = (h - l) / TOP + 1e-12f, inv = 1 / step, add = 0.5f - l * inv;
  for (int i = 0; i < n; i++) q[i] = (uint8_t)(int32_t)(x[i] * inv + add);
  *low = l;
  return step;
}

// matmul: y = x·w + b for n rows.
static void FN(matmul)(const mat *m, const float *restrict x, int n, float *restrict y) {
  uint8_t q[TILE * MAXIN];
  float step[TILE], low[TILE];
  for (int r = 0; r < n; r++) step[r] = FN(quantize)(x + (size_t)r * m->in, m->in, q + r * m->in, &low[r]);
  for (int c = 0; c < m->out; c += 16) {
    const float *scale = m->scale + c, *bias = m->bias + c;
    const int32_t *sum = m->sum + c;
    float last[16] = {0};
    if (m->out - c < 16) bias = __builtin_memcpy(last, bias, 4 * (m->out - c));  // only the real outputs have an offset
    for (int r = 0; r < n; r += 6) {
      int32_t s[6][16];
      int rows = n - r < 6 ? n - r : 6;
      FN(kernel)(q + r * m->in, m->in, rows, m->w + (size_t)c * m->in, m->in / 4, s);
      for (int k = 0; k < rows; k++) {
        float o[16], st = step[r + k], lo = low[r + k] + ZERO * st;
        for (int j = 0; j < 16; j++) o[j] = ((float)s[k][j] * st + (float)sum[j] * lo) * scale[j] + bias[j];
        float *to = y + (size_t)(r + k) * m->out + c;
        if (m->out - c >= 16) __builtin_memcpy(to, o, 64);
        else __builtin_memcpy(to, o, 4 * (m->out - c));
      }
    }
  }
}

static void FN(norm)(const float *restrict x, int n, const float *restrict gamma, const float *restrict beta,
                     float *restrict y) {
  vecf s = {0}, s2 = {0};
  for (int i = 0; i < n; i += 8) {
    vecf v = loadf(x + i);
    s += v;
    s2 += v * v;
  }
  float a = 0, b = 0;
  for (int i = 0; i < 8; i++) a += s[i], b += s2[i];
  a /= n;
  float inv = 1 / sqrtf(b / n - a * a + 1e-6f);
  for (int i = 0; i < n; i++) y[i] = (x[i] - a) * inv * gamma[i] + beta[i];
}

// gelu: x·Φ(x), with Φ(x) − ½ as a polynomial up to |x| = 4 (at most 0.0004 wrong).
static void FN(gelu)(float *x, int n) {
  for (int i = 0; i < n; i += 8) {
    vecf v = loadf(x + i), c = vmax(vmin(v, splat(4)), splat(-4)), t = c * c * 0.125f - 1;
    vecf p = splat(GELU[8]);
    for (int k = 7; k >= 0; k--) p = p * t + GELU[k];
    storef(x + i, v * (0.5f + c * p));
  }
}

// exp for x ≤ 0 (at most 0.0002 wrong)
static inline __attribute__((always_inline)) vecf FN(vexp)(vecf x) {
  x = vmax(x * 1.44269504f, splat(-100));
  veci32 whole = __builtin_convertvector(x, veci32);  // towards 0, so the rest is −1…0
  vecf f = x - __builtin_convertvector(whole, vecf);
  vecf p = 1 + f * (0.693147f + f * (0.240227f + f * (0.0555041f + f * (0.0096181f + f * 0.0013333f))));
  return (vecf)((veci32)p + (whole << 23));
}

// One tile of tokens: normalised, turned into queries, keys and values, and stored as 8 bits per head.
static void FN(qkv)(const job *j, int first, int n) {
  const layer *l = j->l;
  float h[TILE * DIM], y[TILE * 3 * DIM];
  for (int r = 0; r < n; r++) FN(norm)(j->x + (size_t)(first + r) * DIM, DIM, l->gamma1, l->beta1, h + r * DIM);
  FN(matmul)(&l->qkv, h, n, y);
  for (int r = 0; r < n; r++) {
    int win = (first + r) / j->tokens, i = (first + r) % j->tokens;
    for (int hd = 0; hd < HEADS; hd++) {
      const head *p = &j->heads[win * HEADS + hd];
      const float *f = y + r * 3 * DIM + hd * HDIM;
      p->qstep[i] = FN(quantize)(f, HDIM, p->q + i * HDIM, &p->qlow[i]);
      for (int kv = 1; kv <= 2; kv++) {
        f += DIM;
        float top = 1e-12f;
        int8_t b[HDIM];
        vecf m = {0};
        for (int d = 0; d < HDIM; d += 8) {
          vecf v = loadf(f + d);
          m = vmax(m, vmax(v, -v));
        }
        for (int d = 0; d < 8; d++) top = top > m[d] ? top : m[d];
        float inv = 127 / top;
        for (int d = 0; d < HDIM; d++) b[d] = (int8_t)((int32_t)(f[d] * inv + 127.5f) - 127);
        if (kv == 1) {
          int32_t sum = 0;
          for (int d = 0; d < HDIM; d++) sum += b[d];
          p->ksum[i] = sum;
          p->kstep[i] = top / 127;
          for (int g = 0; g < HDIM / 4; g++) memcpy(p->k + i / 16 * 16 * HDIM + g * 64 + i % 16 * 4, b + 4 * g, 4);
        } else {
          p->vstep[i] = top / 127;
          for (int d = 0; d < HDIM; d++) p->v[d / 16 * 16 * p->room + i / 4 * 64 + d % 16 * 4 + i % 4] = b[d];
        }
      }
    }
  }
}

// The attention of one head: for every token a weighted mean of all the values.
static void FN(attend)(const job *j, int which) {
  const head *p = &j->heads[which];
  const int t = j->tokens, room = p->room;
  int32_t vsum[HDIM];
  for (int c = 0; c < HDIM; c += 16) {  // only needed where ZERO is not 0, but cheap
    int32_t s[6][16];
    uint8_t one[MAXTOK];
    memset(one, ZERO + 1, room);
    FN(kernel)(one, room, 1, p->v + c * room, room / 4, s);
    memcpy(vsum + c, s[0], 64);
  }
  for (int r = 0; r < t; r += 6) {
    int rows = t - r < 6 ? t - r : 6;
    int32_t s[6][16];
    float e[6][MAXTOK], mul[6];
    uint8_t q[6 * MAXTOK];
    for (int c = 0; c < room; c += 16) {
      FN(kernel)(p->q + r * HDIM, HDIM, rows, p->k + c * HDIM, HDIM / 4, s);
      for (int k = 0; k < rows; k++) {
        float st = p->qstep[r + k] * ROOT, lo = p->qlow[r + k] * ROOT + ZERO * st;
        for (int i = 0; i < 16; i++)
          e[k][c + i] = ((float)s[k][i] * st + (float)p->ksum[c + i] * lo) * p->kstep[c + i];
      }
    }
    for (int k = 0; k < rows; k++) {
      for (int i = t; i < room; i++) e[k][i] = -1e9f;
      vecf m = splat(-1e9f), sum = {0}, top = {0};
      for (int i = 0; i < room; i += 8) m = vmax(m, loadf(e[k] + i));
      float mx = -1e9f, total = 0, peak = 0;
      for (int i = 0; i < 8; i++) mx = mx > m[i] ? mx : m[i];
      for (int i = 0; i < room; i += 8) {
        vecf v = FN(vexp)(loadf(e[k] + i) - mx);
        sum += v;
        v *= loadf(p->vstep + i);
        top = vmax(top, v);
        storef(e[k] + i, v);
      }
      for (int i = 0; i < 8; i++) total += sum[i], peak = peak > top[i] ? peak : top[i];
      float inv = TOP / peak;
      for (int i = 0; i < room; i++) q[k * room + i] = (uint8_t)(int32_t)(e[k][i] * inv + 0.5f);
      mul[k] = peak / TOP / total;
    }
    for (int c = 0; c < HDIM; c += 16) {
      FN(kernel)(q, room, rows, p->v + c * room, room / 4, s);
      for (int k = 0; k < rows; k++) {
        float *o = j->mid + (size_t)(which / HEADS * t + r + k) * DIM + which % HEADS * HDIM + c;
        for (int i = 0; i < 16; i++) o[i] = (float)(s[k][i] + ZERO * vsum[c + i]) * mul[k];
      }
    }
  }
}

// One tile of tokens through the rest of the layer.
static void FN(rest)(const job *j, int first, int n) {
  const layer *l = j->l;
  const float *x = j->x + (size_t)first * DIM;
  float h[TILE * DIM], big[TILE * 4 * DIM], *y = j->y + (size_t)first * DIM;
  FN(matmul)(&l->out, j->mid + (size_t)first * DIM, n, h);
  for (int i = 0; i < n * DIM; i++) y[i] = x[i] + h[i];
  for (int r = 0; r < n; r++) FN(norm)(y + r * DIM, DIM, l->gamma2, l->beta2, h + r * DIM);
  FN(matmul)(&l->fc1, h, n, big);
  FN(gelu)(big, n * 4 * DIM);
  FN(matmul)(&l->fc2, big, n, h);
  for (int i = 0; i < n * DIM; i++) y[i] += h[i];
}

// One tile of MatMul8.
static void FN(linear)(const linear_job *j, int first, int n) {
  const mat *m = &j->m;
  const float *x = j->x + (size_t)first * m->in;
  float near[TILE * MAXIN];
  if (j->side) {  // 3×3 convolution: each point with its 8 neighbours, column by column, 0 outside the picture
    const int ch = m->in / 9, s = j->side;
    for (int r = 0; r < n; r++)
      for (int k = 0; k < 9; k++) {
        int px = (first + r) % s + k / 3 - 1, py = (first + r) / s + k % 3 - 1;
        float *to = near + (r * 9 + k) * ch;
        if (px < 0 || py < 0 || px >= s || py >= s) memset(to, 0, ch * 4);
        else memcpy(to, j->x + (size_t)(py * s + px) * ch, ch * 4);
      }
    x = near;
  }
  FN(matmul)(m, x, n, j->y + (size_t)first * m->out);
}

static const kind FN(kind) = {FN(qkv), FN(attend), FN(rest), FN(linear)};
