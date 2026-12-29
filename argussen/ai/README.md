# Built-in AI

`argussen-ai` finds people, cars and other objects in a picture. It is a small Go program with a thin C layer
(`ort.c`) that runs the model with [ONNX Runtime](https://onnxruntime.ai) (MIT). ArgusSen starts it as its own process
on `127.0.0.1:32168` when *Built-in AI* is chosen under *Settings → General → AI*; if it stops, the recording goes on and it is started again.

| File | What it does |
|---|---|
| `main.go` | The web request: `POST /v1/vision/detection` with the JPEG in `image` (and `min_confidence`), the same API as CodeProject.AI and Blue Onyx – and `/yuv420p` for a picture straight from the video |
| `picture.go` | Decodes the JPEG and stretches it to the model's size |
| `detect.go` | Turns the model's answer into boxes and names (RF-DETR and RT-DETRv2) |
| `fast.c`, `fast_kernel.h` | Two operations of our own for `rf-detr-n`: a whole backbone layer and matrix products in 8-bit numbers, for PCs (AVX-VNNI, AVX2, SSE4.1) and ARM (NEON) |
| `scale.c` | The loops that stretch a picture |
| `decode.c`, `decode.go` | Unpacks the cameras' video for the server (motion detection, pictures), with FFmpeg's libraries |
| `gpu.c`, `gpu.go` | Runs the model on an Intel graphics chip with OpenVINO |
| `ort.c`, `ort.h` | Opens and runs the model with ONNX Runtime's C API |
| `onnxruntime/` | ONNX Runtime's own C header files (1.32.0, unchanged) |

## The model

No model is included in the app. On first start `rf-detr-n` is downloaded from [ArgusSen/ai-models](https://github.com/ArgusSen/ai-models)
to `/data/models`, which is excluded from backups. `models.sh` pins it to a fixed release and checks its SHA-256, so a changed upload is never used.

`rf-detr-n` is RF-DETR nano rebuilt with `make-model.py` (in ArgusSen/ai-models): the weights are its own, nothing is trained.
It opens only in this program, because of the two operations above. Any other RF-DETR or RT-DETRv2 model in the usual ONNX form works too.

## Building

The app's `Dockerfile` builds it in its own stage, for amd64 and aarch64 alike. `libonnxruntime.so` (1.32.0) is taken
from Microsoft's official Python wheel on PyPI, and the wheel is checked with SHA-256 before it is used. Only functions
that ONNX Runtime has had since 1.17 are used, so the library can be updated without changing the program.

`go test ./...` needs neither ONNX Runtime nor a model. To test with a real model:
`LD_LIBRARY_PATH=<folder with libonnxruntime.so> ARGUSSEN_AI_MODEL=<model.onnx> ARGUSSEN_AI_PICTURE=<picture with a person.jpg> go test ./...`
