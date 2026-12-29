// argussen-ai is ArgusSen's built-in AI: it finds people, cars and other objects in a picture. It runs an RF-DETR or
// RT-DETRv2 model with ONNX Runtime, as its own process – if it stops, the recording goes on.
//
// It answers POST /v1/vision/detection like CodeProject.AI and Blue Onyx do: a form with the JPEG in "image" and, if
// wanted, "min_confidence" (0–1, default 0.5).
//
// POST /v1/vision/detection/yuv420p?width=640&height=480 is the same for a picture straight from the video (ffmpeg's
// yuv420p) as the whole body: nobody has to make a JPEG and unpack it again.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"
)

const maxBody = 30 << 20

type answer struct {
	Success     bool         `json:"success"`
	Error       string       `json:"error,omitempty"`
	Predictions []Prediction `json:"predictions"`
	Count       int          `json:"count"`
	ProcessMs   int64        `json:"processMs"`
}

func main() {
	log.SetFlags(0)
	listen := flag.String("listen", "127.0.0.1:32168", "address and port")
	model := flag.String("model", "", "the model (.onnx), with its object names in a .yaml file of the same name")
	lib := flag.String("onnxruntime", "libonnxruntime.so", "the ONNX Runtime library")
	gpuDir := flag.String("gpu", "", "use an Intel graphics chip, with what is in this folder (models.sh); if it cannot be used, the processor is")
	note := flag.String("note", "", "why a graphics chip that was wanted is not used")
	threads := flag.Int("threads", 2, "CPU threads per picture")
	video := flag.Bool("decode", false, "unpack video for the ArgusSen server (decode.go)")
	flag.Parse()
	if *video {
		decode()
		return
	}

	var d *Detector
	var err error
	if *gpuDir != "" {
		if d, err = openGPU(*gpuDir); err != nil {
			*note = err.Error()
			log.Printf("the graphics chip cannot be used, the processor is used instead: %v", err)
		}
	}
	if d == nil {
		if d, err = openDetector(*lib, *model, *threads); err != nil {
			log.Fatalf("cannot open the model %s: %v", *model, err)
		}
	}
	meter := &gpuMeter{} // opened while it is allowed
	if d.gpu != nil {
		meter.open()
	}
	if err := giveUpRights(); err != nil {
		log.Fatal(err)
	}
	debug.FreeOSMemory()
	if d.gpu != nil {
		log.Printf("ready: on %s, %d×%d", d.name, d.w, d.h)
	} else {
		log.Printf("ready: %s, %d×%d, %d threads", filepath.Base(*model), d.w, d.h, *threads)
	}
	srv := &http.Server{Addr: *listen, Handler: handler(d.Detect, func() device {
		busy, mb := meter.read()
		return device{d.gpu != nil, d.name, *note, busy, mb}
	}), ReadTimeout: 15 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

// giveUpRights: from here on the process is "nobody" – it can read no files of ArgusSen's (recordings, passwords). Only the
// model needed more. A container that may not change user goes on as it is.
func giveUpRights() error {
	if syscall.Geteuid() != 0 {
		return nil
	}
	const nobody = 65534
	err := syscall.Setgroups(nil)
	if err == nil {
		err = syscall.Setgid(nobody)
	}
	if err == nil {
		err = syscall.Setuid(nobody)
	}
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EINVAL) {
		return nil
	}
	return err
}

// device: what the AI runs on, for ArgusSen's Status page (GET /v1/device).
type device struct {
	GPU  bool   `json:"gpu"`
	Name string `json:"name"`
	Note string `json:"note"`     // why the graphics chip that was wanted is not used
	Busy int    `json:"busy_pct"` // how much of the last seconds the chip worked for the AI; -1 = not known
	MB   int    `json:"mem_mb"`   // the memory it has taken (an integrated chip uses the machine's own)
}

func handler(detect func(p *image.YCbCr, minConf float32) ([]Prediction, error), dev func() device) http.Handler {
	turn := make(chan struct{}, 1) // one picture at a time
	fail := func(w http.ResponseWriter, code int, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(answer{Error: err.Error(), Predictions: []Prediction{}})
	}
	// run answers with what is found in the picture that open gives (called when it is this picture's turn)
	run := func(w http.ResponseWriter, r *http.Request, open func() (*image.YCbCr, error)) {
		start := time.Now()
		minConf := 0.5
		if v := r.FormValue("min_confidence"); v != "" {
			var err error
			if minConf, err = strconv.ParseFloat(v, 32); err != nil || !(minConf >= 0 && minConf <= 1) {
				fail(w, http.StatusBadRequest, errors.New("min_confidence must be between 0 and 1"))
				return
			}
		}
		select {
		case turn <- struct{}{}:
		case <-r.Context().Done(): // nobody is waiting for the answer any more
			return
		}
		found, err := func() ([]Prediction, error) {
			defer func() { <-turn }()
			p, err := open()
			if err != nil {
				return nil, err
			}
			return detect(p, float32(minConf))
		}()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(answer{Success: true, Predictions: found, Count: len(found), ProcessMs: time.Since(start).Milliseconds()})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/device", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(dev())
	})
	mux.HandleFunc("POST /v1/vision/detection", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		f, _, err := r.FormFile("image")
		if err != nil {
			fail(w, http.StatusBadRequest, fmt.Errorf("no picture: %w", err))
			return
		}
		defer r.MultipartForm.RemoveAll()
		defer f.Close()
		jpg, err := io.ReadAll(f)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		run(w, r, func() (*image.YCbCr, error) { return decodeJPEG(jpg) })
	})
	mux.HandleFunc("POST /v1/vision/detection/yuv420p", func(w http.ResponseWriter, r *http.Request) {
		width, _ := strconv.Atoi(r.FormValue("width"))
		height, _ := strconv.Atoi(r.FormValue("height"))
		if r.ContentLength < 0 || r.ContentLength > maxBody {
			fail(w, http.StatusBadRequest, errors.New("the picture's length is missing or too large"))
			return
		}
		b := make([]byte, r.ContentLength)
		p, err := rawPicture(b, width, height)
		if err == nil {
			_, err = io.ReadFull(r.Body, b)
		}
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		run(w, r, func() (*image.YCbCr, error) { return p, nil })
	})
	return mux
}
