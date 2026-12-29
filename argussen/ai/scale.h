#include <stddef.h>
#include <stdint.h>

// Stretches one plane to w×h: down the columns first (fewer rows are left for the rest), then along the rows.
// first/weight/taps: target pixel i is made from the taps source pixels from first[i] on, weighted by weight[i*taps].
// line: working memory for sw numbers.
void stretch(const uint8_t *src, size_t stride, int sw, const int32_t *first_x, const float *weight_x, int taps_x,
             const int32_t *first_y, const float *weight_y, int taps_y, float *line, float *dst, int w, int h);

// Turns n numbers of brightness, blue and red difference (0–255) into red, green and blue (0–1) in the same place.
void to_rgb(float *y_r, float *cb_g, float *cr_b, size_t n);
