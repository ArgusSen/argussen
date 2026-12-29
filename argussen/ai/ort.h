// A thin layer over ONNX Runtime's C API: open a model, run it on one picture.
#pragma once
#include <stddef.h>
#include <stdint.h>

typedef struct model model;

// Both return NULL when all is well, otherwise a text the caller frees.
char *model_open(const char *lib, const char *path, int threads, int64_t *height, int64_t *width, model **out);

// in: 1×3×height×width. RF-DETR gives boxes (n×4) and scores (n×classes, logits), labels is NULL.
// RT-DETRv2 gives boxes (n×4), scores (n) and labels (n). The pointers are valid until result_free.
typedef struct {
  const float *boxes, *scores;
  const int64_t *labels;
  int64_t n, classes;
  void *values[3];
} result;
char *model_run(model *m, float *in, result *r);
void result_free(model *m, result *r);
