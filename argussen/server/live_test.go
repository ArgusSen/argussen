package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"argus/media"
)

var decoderBuild struct {
	sync.Once
	path string
	err  error
}

// buildDecoder builds argussen-ai for the tests that unpack video.
func buildDecoder(t *testing.T) {
	t.Helper()
	decoderBuild.Do(func() {
		dir := ""
		for _, d := range []string{"../../argussen-ai", "../ai"} { // here and in the public repository
			if fileExists(filepath.Join(d, "decode.c")) {
				dir = d
			}
		}
		if dir == "" || exec.Command("gcc", "--version").Run() != nil {
			decoderBuild.err = errors.New("no source or no C compiler")
			return
		}
		tmp, _ := os.MkdirTemp("", "decoder")
		decoderBuild.path = filepath.Join(tmp, "argussen-ai")
		cmd := exec.Command("go", "build", "-o", decoderBuild.path, ".")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			decoderBuild.err = errors.New(string(out))
		}
	})
	if decoderBuild.err != nil {
		t.Skip("no decoder: ", decoderBuild.err)
	}
	t.Setenv("ARGUSSEN_DECODER", decoderBuild.path)
}

func TestMain(m *testing.M) {
	code := m.Run()
	pictures.mu.Lock()
	if pictures.cmd != nil {
		pictures.stop()
	}
	pictures.mu.Unlock()
	if decoderBuild.path != "" {
		os.RemoveAll(filepath.Dir(decoderBuild.path))
	}
	os.Exit(code)
}

// testVideo: a moving test picture (320x240, 10 pictures a second, a key frame every second) with sound.
func testVideo(t *testing.T, seconds string, args ...string) []media.Packet {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	args = append([]string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=10", "-f", "lavfi", "-i", "sine=sample_rate=16000", "-t", seconds,
		"-pix_fmt", "yuv420p", "-c:v", "libx264", "-g", "10", "-bf", "0", "-c:a", "aac", "-pes_payload_size", "0"}, args...)
	ts, err := exec.Command("ffmpeg", append(args, "-f", "mpegts", "-")...).Output()
	if err != nil {
		t.Fatal(err)
	}
	var out []media.Packet
	media.ReadTS(bytes.NewReader(ts), func(p media.Packet) {
		if len(out) > 0 || p.Key {
			out = append(out, p)
		}
	})
	return out
}

// ffErrors: what ffmpeg has to say about a file or stream when it unpacks all of it, and how many pictures there are.
func ffErrors(t *testing.T, b []byte, format string) (string, int) {
	t.Helper()
	cmd := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", format, "-i", "pipe:0", "-map", "0", "-f", "framecrc", "-")
	cmd.Stdin = bytes.NewReader(b)
	var msg bytes.Buffer
	cmd.Stderr = &msg
	out, _ := cmd.Output()
	return msg.String(), strings.Count(string(out), "\n0,")
}

// A viewer gets a stream it can play: from the newest key frame on, and everything that comes after that.
func TestLiveView(t *testing.T) {
	buildDecoder(t)
	video := testVideo(t, "4")
	l := liveFor("live-test", "sub")
	l.reset()
	if _, _, _, err := l.join(); err == nil {
		t.Fatal("joined a stream that has not begun")
	}
	n := len(video) * 5 / 8
	for _, p := range video[:n] {
		l.add(p)
	}
	v, got, codec, err := l.join()
	if err != nil || !strings.HasPrefix(codec, "avc1.") || !strings.HasSuffix(codec, ",mp4a.40.2") {
		t.Fatal(codec, err)
	}
	go func() {
		for _, p := range video[n:] {
			l.add(p)
			time.Sleep(time.Millisecond)
		}
		l.reset() // the stream ends: so does the viewer
	}()
	for f := range v.ch {
		got = append(got, f...)
	}
	l.leave(v) // must not matter
	if msg, pics := ffErrors(t, got, "mp4"); msg != "" || pics < 15 || pics > 25 {
		t.Errorf("%d pictures (15–25 expected: from the last key frame before 2.5 s of 4 s) %s", pics, msg)
	}

	// a viewer that takes nothing loses pictures, not the others and not the memory
	for _, p := range video {
		l.add(p)
	}
	v, _, _, _ = l.join()
	for range 5 {
		for _, p := range video {
			l.add(p)
		}
	}
	if len(v.ch) != viewQueue || !v.waitKey {
		t.Errorf("%d fragments wait for a hanging viewer", len(v.ch))
	}
	l.leave(v)
	l.reset()
}

// A camera on wifi sends its pictures unevenly. Every one must be shown exactly until the next: browsers stop at holes,
// and throw away everything until the next key frame when a step is more than twice the picture's time before it.
func TestLiveUnevenCamera(t *testing.T) {
	buildDecoder(t)
	video := slices.DeleteFunc(testVideo(t, "4"), func(p media.Packet) bool { return p.Audio })
	for i := 1; i < len(video); i++ {
		video[i].DTS = video[i-1].DTS + []int64{3000, 9000, 6000, 3000, 3000, 12000}[i%6]
		video[i].PTS = video[i].DTS
	}
	l := liveFor("uneven-test", "main")
	l.reset()
	n := len(video) / 2
	for _, p := range video[:n] {
		l.add(p)
	}
	v, got, _, err := l.join()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range video[n:] {
		l.add(p)
	}
	l.reset()
	for f := range v.ch {
		got = append(got, f...)
	}
	next, pics := uint64(0), 0
	for {
		i := bytes.Index(got, []byte("tfdt"))
		if i < 0 {
			break
		}
		at := binary.BigEndian.Uint64(got[i+8:])
		j := bytes.Index(got, []byte("trun"))
		if pics++; next != 0 && at != next {
			t.Fatalf("picture %d begins at %d, the one before it ends at %d", pics, at, next)
		}
		next, got = at+uint64(binary.BigEndian.Uint32(got[j+16:])), got[j+16:]
	}
	if pics < n-1 {
		t.Errorf("only %d pictures", pics)
	}
}

// HLS: the first request already gives a playlist, the segments fit together, and nothing is made when nobody asks.
func TestLiveHLS(t *testing.T) {
	video := testVideo(t, "20")
	l := liveFor("hls-test", "main")
	l.reset()
	third := len(video) / 3
	for _, p := range video[:third] {
		l.add(p)
	}
	if l.hls != nil || l.hlsFile("5.ts", "") != nil {
		t.Fatal("HLS is made although nobody asked")
	}
	var ts []byte
	seen := map[string]bool{}
	fetch := func() {
		list := string(l.hlsFile("index.m3u8", "?token=abc"))
		for _, line := range strings.Split(list, "\n") {
			if name, ok := strings.CutSuffix(line, ".ts?token=abc"); ok && !seen[name] {
				seen[name] = true
				b := l.hlsFile(name+".ts", "")
				if b == nil {
					t.Fatal("listed, but not there: ", name)
				}
				ts = append(ts, b...)
			}
		}
		if len(seen) == 0 {
			t.Fatalf("no segments in %q", list)
		}
	}
	fetch()
	for i, p := range video[third:] {
		if l.add(p); i%15 == 0 {
			fetch()
		}
	}
	if msg, pics := ffErrors(t, ts, "mpegts"); msg != "" || pics < 120 {
		t.Errorf("%d pictures in %d segments: %s", pics, len(seen), msg)
	}
	if len(l.hls.segs) != hlsKept {
		t.Errorf("%d segments kept", len(l.hls.segs))
	}
	l.hls.asked = time.Now().Add(-2 * hlsIdle)
	if l.add(video[0]); l.hls != nil {
		t.Error("HLS goes on although nobody asks any more")
	}
	l.reset()
}

// The recording: whole files that ffmpeg reads without errors, also when the drive fails and comes back.
func TestRecorder(t *testing.T) {
	video := testVideo(t, "3")
	dir := filepath.Join(t.TempDir(), "door", "sub")
	var last error
	rec := newRecorder(dir, true, func(err error) { last = err })
	for _, p := range video {
		rec.add(p)
	}
	rec.minute-- // as if a minute had passed
	for _, p := range video {
		rec.add(p)
	}
	rec.close()
	files, _ := filepath.Glob(filepath.Join(dir, "2*", "*.ts"))
	if len(files) == 0 || last != nil { // two files with the same name if it all took less than a second
		t.Fatal(files, last)
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if msg, pics := ffErrors(t, b, "mpegts"); msg != "" || pics != 30 {
			t.Errorf("%s: %d pictures %s", f, pics, msg)
		}
		if tsAudio(f) != 1 {
			t.Error("no sound track")
		}
		media.ReadTS(bytes.NewReader(b[:188*40]), func(p media.Packet) {
			if p.Key && p.DTS != recFirst {
				t.Errorf("the file starts at %d", p.DTS)
			}
		})
	}
	if rec.lastSize == 0 {
		t.Error("the size of the finished minute is unknown")
	}
	// the folder cannot be written
	os.WriteFile(dir+"-file", nil, 0o644)
	rec = newRecorder(dir+"-file", true, func(err error) { last = err })
	rec.add(video[0])
	rec.close()
	if last == nil || !strings.Contains(last.Error(), "cannot record") {
		t.Error("no error for a drive that cannot be written: ", last)
	}
}

// A decoder that dies takes nothing with it: the next key frame is unpacked by a new one.
func TestDecoderComesBack(t *testing.T) {
	buildDecoder(t)
	video := testVideo(t, "2", "-an")
	ps, err := pictures.open()
	if err != nil {
		t.Fatal(err)
	}
	defer pictures.close(ps)
	f, errs, err := pictures.next(ps, video[:3])
	if err != nil || errs != 0 || f.W != 320 || f.H != 240 {
		t.Fatal(f, errs, err)
	}
	first := f.clone()
	if f, _, err = pictures.next(ps, video[3:5]); err != nil || &f.YUV[0] == &first.YUV[0] || bytes.Equal(f.YUV, first.YUV) {
		t.Fatal("the second picture is the first again: ", err)
	}
	pictures.cmd.Process.Kill()
	if _, _, err = pictures.next(ps, video[5:6]); err == nil {
		t.Fatal("no error from a dead decoder")
	}
	if _, _, err = pictures.next(ps, video[6:7]); err != errNeedKey {
		t.Fatal("a new decoder must begin with a key frame: ", err)
	}
	if f, _, err = pictures.next(ps, video[10:12]); err != nil || f.W != 320 {
		t.Fatal(err)
	}
	// garbage is an error for this stream only
	if _, errs, _ = pictures.next(ps, []media.Packet{{Key: true, Data: append([]byte{0, 0, 1, 0x65}, bytes.Repeat([]byte{0x5a}, 5000)...)}}); errs == 0 {
		t.Error("garbage gave no error")
	}
	if w, h, err := pictures.size(video[0]); w != 320 || h != 240 || err != nil {
		t.Error(w, h, err)
	}
}

// Closing and starting streams must not leave the decoder or the slots behind.
func TestDecoderSlots(t *testing.T) {
	var l []*picStream
	for range picStreams {
		s, err := pictures.open()
		if err != nil {
			break
		}
		l = append(l, s)
	}
	if _, err := pictures.open(); err == nil {
		t.Error("more streams than there is room for")
	}
	for _, s := range l {
		pictures.close(s)
	}
	if s, err := pictures.open(); err != nil {
		t.Error(err)
	} else {
		pictures.close(s)
	}
}

// After the drive has failed, the recording goes on in a new file that begins with a key frame.
func TestRecorderAfterAFailure(t *testing.T) {
	video := testVideo(t, "2")
	base := t.TempDir()
	dir := filepath.Join(base, "sub")
	os.WriteFile(dir, nil, 0o644) // a file where the folder should be: writing fails
	oks := make(chan bool, 100)
	rec := newRecorder(dir, true, func(err error) { oks <- err == nil })
	rec.add(video[0])
	rec.flush()
	if <-oks {
		t.Fatal("no error")
	}
	os.Remove(dir)
	time.Sleep(5100 * time.Millisecond)
	for _, p := range video[1:] { // begins in the middle of a group
		rec.add(p)
	}
	rec.close()
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*.ts"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	b, _ := os.ReadFile(files[0])
	if msg, pics := ffErrors(t, b, "mpegts"); msg != "" || pics != 10 || tsAudio(files[0]) != 1 {
		t.Errorf("%d pictures, want the 10 from the second key frame: %s", pics, msg)
	}
}

// Broken and mixed-up H.264 and H.265 must not stop the decoder. (After changes in decode.c run it with a decoder built
// with go build -asan as well, and more rounds.)
func TestDecoderGetsNonsense(t *testing.T) {
	buildDecoder(t)
	h264 := testVideo(t, "3", "-an")
	hevc := testVideo(t, "3", "-an", "-c:v", "libx265", "-x265-params", "log-level=none:keyint=10")
	rng := rand.New(rand.NewSource(1))
	ps, _ := pictures.open()
	gen := pictures.gen
	for i := range 300 {
		src := h264
		if i%2 == 0 {
			src = hevc
		}
		n := rng.Intn(20)
		var batch []media.Packet
		for k := range 1 + rng.Intn(4) {
			p := src[(n+k)%len(src)]
			if k == 0 {
				p = src[0]
			}
			p.Data = append([]byte(nil), p.Data...)
			for range rng.Intn(12) {
				p.Data[rng.Intn(len(p.Data))] = byte(rng.Intn(256))
			}
			if rng.Intn(10) == 0 {
				p.Data = p.Data[:rng.Intn(len(p.Data))]
			}
			if rng.Intn(20) == 0 {
				p.HEVC = !p.HEVC
			}
			batch = append(batch, p)
		}
		if i%5 == 0 {
			pictures.still(batch[0], 64, func(*Frame, picAnswer) {})
			continue
		}
		if i%50 == 49 {
			pictures.close(ps)
			ps, _ = pictures.open()
		}
		pictures.next(ps, batch)
	}
	pictures.close(ps)
	if pictures.cmd == nil || pictures.gen > gen+1 {
		t.Error("the decoder stopped")
	}
}
