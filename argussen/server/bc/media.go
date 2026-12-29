package bc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"time"
)

// The media packets' "magic" (the first 4 bytes, read as text).
var (
	magicIFrame = []byte("00dc")
	magicPFrame = []byte("01dc")
	magicInfo1  = []byte("1001")
	magicInfo2  = []byte("1002")
	magicAAC    = []byte("05wb")
	magicADPCM  = []byte("02wb")
)

// Frame is one video frame as H.264/H.265 Annex-B (with start codes), ready for ffmpeg.
type Frame struct {
	Key    bool
	Codec  string // "H264" or "H265"
	Micros uint32 // the camera's own time counter (microseconds)
	Data   []byte
}

// Stats are counted continuously so they can be shown/logged.
type Stats struct {
	Frames, KeyFrames, Bytes, Skipped int64
	Width, Height                     int
	OnInfo                            func(w, h int) // called when the camera reports the frame size
	// OnAlarm, if set, asks the camera for its alarm events on the same connection and gets their states
	// (alarm.go) – e.g. a doorbell press without an extra login on the camera
	OnAlarm func(states []string)
	// OnAudio, if set, gets the camera's sound: one AAC frame with its ADTS header, valid only during the call.
	// Not set = the sound is skipped as before (ADPCM from old models is always skipped).
	OnAudio func(adts []byte)
}

var streamIDs = map[string]byte{"mainStream": 0, "subStream": 1, "externStream": 4}

// Stream logs in, asks for a stream ("mainStream", "subStream" or "externStream") and calls
// onFrame for every video frame until ctx is cancelled or the connection dies. At the end stop is sent
// (otherwise the camera refuses new connections for a few minutes).
func Stream(ctx context.Context, addr, user, pass, streamType string, onFrame func(Frame), st *Stats) error {
	sid, ok := streamIDs[streamType]
	if !ok {
		return fmt.Errorf("unknown stream %q", streamType)
	}
	c, err := Dial(addr, user, pass, 15*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.counter++
	enc := uint32(0) | uint32(sid)<<8 | uint32(c.counter)<<16 // [channel, stream, counter, handle]
	handle := 0
	if sid != 0 {
		handle = 256 * int(sid)
	}
	preview := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\" ?>\n<body>\n<Preview version=\"1.1\">\n<channelId>0</channelId>\n<handle>%d</handle>\n<streamType>%s</streamType>\n</Preview>\n</body>\n", handle, streamType)
	if err := c.send(msgPreview, enc, nil, []byte(preview)); err != nil {
		return err
	}
	if st != nil && st.OnAlarm != nil {
		if err := c.askForAlarms(); err != nil {
			return err
		}
	}
	defer func() {
		c.send(msgStop, enc, nil, []byte(preview))
		c.send(msgLogout, 0, nil, nil)
		time.Sleep(200 * time.Millisecond)
	}()

	// ping every 10 seconds so the camera does not close the session
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				c.nc.Close()
				return
			case <-t.C:
				c.send(msgPing, 0, nil, nil)
			}
		}
	}()

	var asm assembler
	for {
		c.nc.SetReadDeadline(time.Now().Add(20 * time.Second))
		m, err := c.readMsgReuse() // used up below before the next message is read
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if m.MsgID == msgAlarm && st != nil && st.OnAlarm != nil {
			c.handleAlarm(m, st.OnAlarm)
			continue
		}
		if m.MsgID != msgPreview {
			continue // ping answers etc.
		}
		if m.Status != 200 && m.Status != 0 {
			return fmt.Errorf("the camera refused the stream (status %d)", m.Status)
		}
		asm.push(m.Ext, m.rawPay, c.decryptInPlace, st, onFrame)
	}
}

var binaryDataTag = []byte("<binaryData>1</binaryData>")

// assembler puts the media packets together from the messages of a stream. Its buffer is kept and reused: what is left
// after the complete packets is moved to the start (before, the buffer was cut from the front, so it kept shrinking
// and had to be made again – most of the memory the program used per second).
type assembler struct {
	buf      []byte // the media packet(s) being assembled
	inPacket bool
	skip     int // padding of the last packet that has not arrived yet (it comes first in the next message)
}

// push adds one message (ext = the decrypted extension, pay = the raw content; its first encryptLen bytes are
// encrypted and decrypted here with decrypt) and calls onFrame for every complete frame. onFrame gets its own copy of
// the frame data.
func (a *assembler) push(ext, pay []byte, decrypt func([]byte), st *Stats, onFrame func(Frame)) {
	enc := 0
	if len(ext) > 0 {
		if bytes.Contains(ext, binaryDataTag) {
			// a new media packet starts here; leftovers from the previous one are padding
			a.buf = a.buf[:0]
			a.inPacket = true
			a.skip = 0
		}
		if n, ok := tagInt(ext, "encryptLen"); ok && n > 0 {
			enc = min(n, len(pay))
		}
	}
	if !a.inPacket {
		return
	}
	at := len(a.buf)
	a.buf = append(a.buf, pay...)
	if enc > 0 {
		decrypt(a.buf[at : at+enc])
	}
	if debug && len(ext) > 0 {
		p := a.buf[at:]
		fmt.Printf("message: ext=%q pay=%d byte, start=% x\n", ext, len(p), p[:min(16, len(p))])
	}
	if a.skip > 0 {
		n := min(a.skip, len(a.buf))
		a.buf = a.buf[:copy(a.buf, a.buf[n:])]
		a.skip -= n
	}
	// take out all complete packets in the buffer
	off := 0
	for len(a.buf)-off >= 4 {
		n, f, done, perr := parsePacket(a.buf[off:], st)
		if perr != nil {
			if st != nil {
				st.Skipped++
			}
			a.buf = a.buf[:0]
			a.inPacket = false
			return
		}
		if !done {
			break
		}
		if f != nil {
			if st != nil {
				st.Frames++
				st.Bytes += int64(len(f.Data))
				if f.Key {
					st.KeyFrames++
				}
			}
			onFrame(*f)
		}
		off += n
	}
	if off > len(a.buf) { // the padding continues in the next message
		a.skip = off - len(a.buf)
		off = len(a.buf)
	}
	if off > 0 { // (nothing to move while a big frame is still arriving)
		a.buf = a.buf[:copy(a.buf, a.buf[off:])]
	}
}

var debug = os.Getenv("BCDEBUG") != ""

func pad8(n int) int { return (n + 7) &^ 7 }

// parsePacket reads one media packet from the start of b. done=false: data is missing. n = bytes used (incl. padding to 8).
func parsePacket(b []byte, st *Stats) (n int, f *Frame, done bool, err error) {
	if len(b) < 8 {
		return 0, nil, false, nil
	}
	mg := b[:4]
	le := binary.LittleEndian
	switch {
	case bytes.Equal(mg, magicIFrame) || bytes.Equal(mg, magicPFrame):
		key := bytes.Equal(mg, magicIFrame)
		if len(b) < 24 {
			return 0, nil, false, nil
		}
		codec := string(b[4:8])
		size := int(le.Uint32(b[8:]))
		// byte 12: the length of the extra header field after the fixed 24 bytes (I-frames: 8 = the camera's clock,
		// some models: 80–352 bytes of metadata). The frame starts after it and is size bytes long.
		extra := int(le.Uint32(b[12:]))
		micros := le.Uint32(b[16:])
		if size <= 0 || size > 8<<20 || extra < 0 || extra > 64<<10 {
			return 0, nil, false, errors.New("invalid frame size")
		}
		hl := 24 + extra
		total := hl + size
		if len(b) < total {
			return 0, nil, false, nil
		}
		data := b[hl:total]
		// safety: the frame must start with a start code; otherwise find it in the prefix
		if !bytes.HasPrefix(data, []byte{0, 0, 0, 1}) && !bytes.HasPrefix(data, []byte{0, 0, 1}) {
			i := bytes.Index(b[hl:total], []byte{0, 0, 0, 1})
			if i < 0 {
				return 0, nil, false, errors.New("no start code in the frame")
			}
			data = b[hl+i : total]
		}
		out := make([]byte, len(data))
		copy(out, data)
		return pad8(total), &Frame{Key: key, Codec: codec, Micros: micros, Data: out}, true, nil
	case bytes.Equal(mg, magicInfo1) || bytes.Equal(mg, magicInfo2):
		hl := int(le.Uint32(b[4:]))
		if hl < 8 || hl > 4096 {
			hl = 32
		}
		if len(b) < hl {
			return 0, nil, false, nil
		}
		if st != nil && hl >= 16 {
			st.Width, st.Height = int(le.Uint32(b[8:])), int(le.Uint32(b[12:]))
			if st.OnInfo != nil {
				st.OnInfo(st.Width, st.Height)
			}
		}
		return pad8(hl), nil, true, nil
	case bytes.Equal(mg, magicAAC) || bytes.Equal(mg, magicADPCM):
		size := int(le.Uint16(b[4:]))
		total := 8 + size
		if len(b) < total {
			return 0, nil, false, nil
		}
		if a := b[8:total]; st != nil && st.OnAudio != nil && bytes.Equal(mg, magicAAC) && len(a) > 7 && a[0] == 0xff && a[1]&0xf0 == 0xf0 {
			st.OnAudio(a)
		}
		return pad8(total), nil, true, nil
	}
	return 0, nil, false, fmt.Errorf("unknown packet %q", mg)
}
