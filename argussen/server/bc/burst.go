package bc

import (
	"io"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// burstReader reads from a camera without waking up for every network packet: a picture comes as 20–200 of them, and
// its length is known, so the system is asked to wake us when all of it is there (SO_RCVLOWAT).
type burstReader struct {
	raw  syscall.RawConn
	want int // so much is still missing; set before a read (readMsgBody)
}

func newBurstReader(nc net.Conn) (*burstReader, error) {
	sc, ok := nc.(syscall.Conn)
	if !ok {
		return nil, syscall.ENOTSOCK
	}
	raw, err := sc.SyscallConn()
	return &burstReader{raw: raw}, err
}

func (b *burstReader) Read(p []byte) (n int, err error) {
	// not more than the socket's buffer can surely hold; the system also wakes us when that is full or the camera is gone
	want, waited := min(b.want, len(p), 256<<10), false
	e := b.raw.Read(func(fd uintptr) bool {
		if !waited {
			waited = true
			if have, err := unix.IoctlGetInt(int(fd), unix.TIOCINQ); err == nil && have < want {
				unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVLOWAT, max(want, 1))
				return false
			}
		}
		for n, err = unix.Read(int(fd), p); err == unix.EINTR; {
			n, err = unix.Read(int(fd), p)
		}
		if err == unix.EAGAIN {
			unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVLOWAT, 1)
			return false
		}
		return true
	})
	if e != nil { // closed or too late
		return 0, e
	}
	if n = max(n, 0); n == 0 && err == nil {
		err = io.EOF
	}
	b.want -= n
	return n, err
}
