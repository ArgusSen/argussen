# Third-party software

ArgusSen itself is released under the MIT License (see `LICENSE`). The projects below keep their own licenses. It builds on the following
projects. Thank you to everyone behind them.

## Included in the app

| Project | Used for | License |
|---|---|---|
| [ONNX Runtime](https://onnxruntime.ai) by Microsoft | Runs the AI models | MIT (+ its own third-party notices) |
| [hls.js](https://github.com/video-dev/hls.js) 1.6.19 (`argussen/web/hls.min.js`, unchanged release build) | Video playback in the browser | Apache-2.0 |
| [FFmpeg](https://ffmpeg.org) (Debian package) | RTSP and FLV connections to cameras, clips, unpacking video for the motion detection and the AI | LGPL-2.1+ / GPL-2+ (Debian build). Source: https://packages.debian.org/source/trixie/ffmpeg |
| [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) and modernc.org libraries | Database (pure Go SQLite) | BSD-3-Clause |
| Go standard library and golang.org/x | Server | BSD-3-Clause |
| github.com/google/uuid, remyoudompheng/bigfft | Dependencies of the database | BSD-3-Clause |
| github.com/dustin/go-humanize, mattn/go-isatty, ncruces/go-strftime | Dependencies of the database | MIT |
| Home Assistant base images (the app), [Debian](https://www.debian.org) (the standalone server) | Container base | Apache-2.0 / Debian licenses |

The licence texts of the libraries built into the server are in the images and the download in `/opt/argus/licenses`.
The licence and notices of ONNX Runtime are included in the app image as `/opt/argus/ai/LICENSE.onnxruntime` and
`ThirdPartyNotices.onnxruntime.txt`. Its C header files are also in the source (`argussen/ai/onnxruntime/`, unchanged).

The built-in AI (`argussen-ai`) was written for ArgusSen. How a picture is prepared for the models and how their answers
are read follows [Blue Onyx](https://github.com/xnorpx/blue-onyx) by Marcus Asteborg (MIT), which was the built-in AI
until 1.3.0; it answers with the same CodeProject.AI-compatible API. The license of Blue Onyx:

```
MIT License

Copyright (c) 2024 Marcus Asteborg

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

## Downloaded when you choose the built-in AI

The AI model is not part of ArgusSen. It is downloaded on first use:

| Model | Source | Original project | License |
|---|---|---|---|
| rf-detr-n | [ArgusSen/ai-models](https://github.com/ArgusSen/ai-models) – rebuilt by ArgusSen (modified: 8-bit numbers, new graph) from [xnorpx/rf-detr](https://huggingface.co/xnorpx/rf-detr) | [RF-DETR](https://github.com/roboflow/rf-detr) by Roboflow | Apache-2.0 |

## Downloaded when you switch on *AI on the graphics chip*

Not part of ArgusSen either. The package from [ArgusSen/ai-models](https://github.com/ArgusSen/ai-models) (release `gpu-v1`) has unchanged libraries,
with their license texts in its folder `licenses`, and a small helper of ArgusSen's own (`libcpus.so`, MIT):

| Project | Used for | License |
|---|---|---|
| [OpenVINO](https://github.com/openvinotoolkit/openvino) by Intel | Runs the AI model on the graphics chip | Apache-2.0 |
| [Intel compute runtime](https://github.com/intel/compute-runtime) and [graphics compiler](https://github.com/intel/intel-graphics-compiler) | The graphics chip's driver | MIT (the compiler also has parts under other licenses) |
| OpenCL loader | Finds the driver | BSD-2-Clause |
| rf-detr-n, converted to 16-bit numbers | The AI model | Apache-2.0 |

## Names

"Reolink" and "Argus" (a Reolink camera series) are trademarks of their owners, as are the other camera
brands named in ArgusSen (D-Link, Hikvision, Annke, HiLook, Dahua, Amcrest, Lorex, Imou, Axis, TP-Link, Tapo, VIGI,
Uniview, Foscam, Ubiquiti, UniFi) and ONVIF. The brand names are only used to describe which cameras ArgusSen
can connect to. ArgusSen is an independent project and is not affiliated with or endorsed by any of them or by
Home Assistant.
