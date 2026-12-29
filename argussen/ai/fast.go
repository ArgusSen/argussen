package main

/*
#include "fast.h"
*/
import "C"

// fastCheck: how far the fast calculations are from plain ones, for the test (cgo cannot be used in a test file).
func fastCheck(kind, attention int) float64 {
	return float64(C.fast_check(C.int(kind), C.int(attention)))
}
