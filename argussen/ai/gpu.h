// The model on an Intel graphics chip, through OpenVINO's C API. The libraries, Intel's driver and the model are not part of the
// program: they are in a folder of their own that is only downloaded when it is wanted (models.sh, ai-model/gpu).
#include "ort.h"

typedef struct gpu gpu;

// dir: the folder. name: what the chip is called (the caller frees it). NULL when all is well, otherwise a text the caller frees.
char *gpu_open(const char *dir, int64_t *height, int64_t *width, char **name, gpu **out);

// As model_run. The pointers in r are valid until the next call.
char *gpu_run(gpu *g, const float *in, result *r);
