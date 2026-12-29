package main

// Unpacking the video. One small process (argussen-ai -decode) does it for all cameras: the sub streams for the motion
// detection and, now and then, a full-resolution key frame (detail.go). It has no rights, and if it stops – e.g. because
// of a broken stream – it is started again; the recording and the live view do not need it.
//
// The pictures come in memory both processes share, so they are never copied through a pipe.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"argus/media"

	"golang.org/x/sys/unix"
)

const (
	picSize    = 8 << 20 // room for one picture (yuv420p, up to 5.5 megapixels); only what is used takes memory
	picStreams = 128     // streams with two pictures each, filled in turn
	picStill   = 256     // decode.c: a decoder for single pictures
)

type pictureProc struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	gen  int // counts the starts: a new process knows nothing about the streams
	in   *bufio.Writer
	inF  *os.File
	out  *os.File
	file *os.File // the shared memory …
	mem  []byte   // … as the server sees it
	used [picStreams]bool
}

var pictures = &pictureProc{}

var (
	errNeedKey   = errors.New("waiting for a key frame")
	errTooBig    = errors.New("the sub stream sends full resolution")
	errNoPicture = errors.New("no picture could be unpacked")
)

// picStream is one camera's sub stream in the decoder.
type picStream struct{ id, gen, turn int }

type picAnswer struct{ OK, W, H, SourceW, SourceH, Errors uint32 }

// decoderPath: argussen-ai lies next to the server or, in the images, in /opt/argus/ai.
func decoderPath() string {
	if p := os.Getenv("ARGUSSEN_DECODER"); p != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(exe), "argussen-ai"); fileExists(p) {
			return p
		}
	}
	return "/opt/argus/ai/argussen-ai"
}

// startWithoutRights starts a program that reads what cameras send: as "nobody" and without the server's environment
// (which can hold Home Assistant's token). Where that is not possible (a container that may not change user), it runs as
// the server does. make prepares the command; it is called again for the second try.
func startWithoutRights(make func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := make()
	cmd.Env = childEnv
	if os.Geteuid() == 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
		err := cmd.Start()
		if !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EINVAL) {
			return cmd, err
		}
		cmd = make()
		cmd.Env = childEnv
	}
	return cmd, cmd.Start()
}

// outputWithoutRights runs such a program to its end and returns what it writes.
func outputWithoutRights(make func() *exec.Cmd) ([]byte, error) {
	var out bytes.Buffer
	cmd, err := startWithoutRights(func() *exec.Cmd {
		cmd := make()
		cmd.Stdout = &out
		return cmd
	})
	if err == nil {
		err = cmd.Wait()
	}
	return out.Bytes(), err
}

var childEnv = func() []string {
	env := []string{"TZ=UTC"}
	for _, k := range []string{"PATH", "LD_LIBRARY_PATH"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}()

func (d *pictureProc) start() error {
	if d.mem == nil {
		fd, err := unix.MemfdCreate("pictures", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
		if err != nil {
			return err
		}
		size := (2*picStreams + 1) * picSize
		if err = unix.Ftruncate(fd, int64(size)); err == nil {
			// the other process must not be able to make it smaller: reading what is gone would stop the server
			_, err = unix.FcntlInt(uintptr(fd), unix.F_ADD_SEALS, unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL)
		}
		if err == nil {
			d.mem, err = unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		}
		if err != nil {
			unix.Close(fd)
			return err
		}
		d.file = os.NewFile(uintptr(fd), "pictures")
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer inR.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		inW.Close()
		return err
	}
	defer outW.Close()
	cmd, err := startWithoutRights(func() *exec.Cmd {
		cmd := exec.Command(decoderPath(), "-decode")
		cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = inR, outW, log.Writer(), []*os.File{d.file}
		return cmd
	})
	if err != nil {
		inW.Close()
		outR.Close()
		return err
	}
	d.cmd, d.inF, d.in, d.out = cmd, inW, bufio.NewWriterSize(inW, 64<<10), outR
	d.gen++
	return nil
}

func (d *pictureProc) stop() {
	d.cmd.Process.Kill()
	d.cmd.Wait()
	d.inF.Close()
	d.out.Close()
	d.cmd = nil
}

// ask sends packets to the decoder and waits for the picture after the last one (d.mu is held).
func (d *pictureProc) ask(stream int, packets []media.Packet, at, maxW int) (a picAnswer, err error) {
	if d.cmd == nil {
		if err := d.start(); err != nil {
			return a, fmt.Errorf("the video cannot be unpacked: %w", err)
		}
	}
	limit := time.Now().Add(5 * time.Second)
	d.inF.SetWriteDeadline(limit)
	d.out.SetReadDeadline(limit)
	hevc := uint32(0)
	if packets[0].HEVC {
		hevc = 1
	}
	le := binary.LittleEndian
	h := le.AppendUint32(nil, 0)
	for _, v := range []uint32{uint32(stream), hevc, uint32(len(packets)), uint32(maxW)} {
		h = le.AppendUint32(h, v)
	}
	d.in.Write(le.AppendUint64(le.AppendUint64(h, uint64(at)), picSize))
	for _, p := range packets {
		d.in.Write(le.AppendUint32(nil, uint32(len(p.Data))))
		d.in.Write(p.Data)
	}
	if err = d.in.Flush(); err == nil {
		var b [24]byte
		if _, err = io.ReadFull(d.out, b[:]); err == nil {
			binary.Decode(b[:], le, &a)
			// the process reads what strangers send: its answer is checked like theirs
			if a.OK == 0 || a.W >= 2 && a.H >= 2 && a.W%2 == 0 && a.H%2 == 0 && uint64(a.W)*uint64(a.H)*3/2 <= picSize {
				return a, nil
			}
			err = errors.New("impossible answer")
		}
	}
	d.stop()
	return a, fmt.Errorf("the video decoder stopped: %w", err)
}

// open reserves a decoder and two pictures for a stream.
func (d *pictureProc) open() (*picStream, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i, u := range d.used {
		if !u {
			d.used[i] = true
			return &picStream{id: i}, nil
		}
	}
	return nil, errors.New("too many cameras")
}

func (d *pictureProc) close(s *picStream) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.used[s.id] = false
	if d.cmd != nil && s.gen == d.gen {
		d.inF.SetWriteDeadline(time.Now().Add(time.Second))
		d.in.Write(binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, 1), uint32(s.id)))
		d.in.Write(make([]byte, 28))
		d.in.Flush()
	}
}

// next unpacks a stream's packets and returns the newest picture. It is valid until next has been called twice more.
func (d *pictureProc) next(s *picStream, packets []media.Packet) (f *Frame, errs int, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if (d.cmd == nil || s.gen != d.gen) && !packets[0].Key {
		return nil, 0, errNeedKey
	}
	at := (2*s.id + s.turn) * picSize
	a, err := d.ask(s.id, packets, at, 0)
	if err != nil {
		return nil, 0, err
	}
	s.gen = d.gen
	if a.SourceW == 0 {
		return nil, int(a.Errors), errNoPicture
	}
	if a.OK == 0 || subTooBig(int(a.W), int(a.H)) {
		return nil, int(a.Errors), fmt.Errorf("%w (%dx%d)", errTooBig, a.SourceW, a.SourceH)
	}
	s.turn ^= 1
	return &Frame{W: int(a.W), H: int(a.H), YUV: d.mem[at:][:a.W*a.H*3/2], At: time.Now()}, int(a.Errors), nil
}

// still unpacks one key frame, made at most maxW wide, and calls fn with it. The picture is only valid in fn.
func (d *pictureProc) still(key media.Packet, maxW int, fn func(*Frame, picAnswer)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	const at = 2 * picStreams * picSize
	a, err := d.ask(picStill, []media.Packet{key}, at, maxW)
	if err == nil && a.OK == 0 {
		err = errNoPicture
	}
	if err == nil {
		fn(&Frame{W: int(a.W), H: int(a.H), YUV: d.mem[at:][:a.W*a.H*3/2]}, a)
	}
	return err
}

// size: how large the pictures of a stream are.
func (d *pictureProc) size(key media.Packet) (w, h int, err error) {
	err = d.still(key, 64, func(_ *Frame, a picAnswer) { w, h = int(a.SourceW), int(a.SourceH) })
	return
}
