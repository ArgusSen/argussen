package main

/*
#include "decode.h"
*/
import "C"

import (
	"log"
	"os"
	"syscall"
	"unsafe"
)

// decode (argussen-ai -decode, started by the ArgusSen server): unpacks the video of all cameras. It is a process of its
// own because it reads what the cameras send: if a broken or hostile stream ever got the better of it, it would be in a
// process without rights that has no files, no camera passwords and no recordings.
//
// Requests come on stdin and are answered on stdout; the pictures go into the shared memory the server gave as file 3.
func decode() {
	st, err := os.NewFile(3, "pictures").Stat()
	if err != nil {
		log.Fatal("-decode is only for the ArgusSen server")
	}
	mem, err := syscall.Mmap(3, 0, int(st.Size()), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		log.Fatal(err)
	}
	if msg := C.decode_run(0, 1, unsafe.Pointer(&mem[0]), C.ulong(len(mem))); msg != nil {
		log.Fatal(C.GoString(msg))
	}
}
