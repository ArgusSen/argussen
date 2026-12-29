// Two operations for the models made by make-model.py, faster than ONNX Runtime's own: the matrices are 8 bits all the
// way – also in the attention – and the numbers stay in the processor's cache.
//   argussen.VitLayer  a transformer layer of RF-DETR's backbone (DINOv2-small, 384 wide)
//   argussen.MatMul8   x·w + b, also for 3×3 convolutions
#include "onnxruntime/onnxruntime_c_api.h"

OrtStatus *fast_register(const OrtApi *a, OrtSessionOptions *o);

double fast_check(int kind, int attention);  // for the test, see fast_check.h
