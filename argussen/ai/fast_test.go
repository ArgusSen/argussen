package main

import "testing"

// Every kind of processor this computer can act as must give the same as a plain calculation, within what 8 bits give.
func TestFastOperations(t *testing.T) {
	tried := 0
	for kind := range 3 {
		m, a := fastCheck(kind, 0), fastCheck(kind, 1)
		if m == -1 {
			continue // this computer does not have it
		}
		tried++
		if !(m >= 0 && m < 0.02) || !(a >= 0 && a < 0.06) {
			t.Errorf("kind %d: matrix %.4f, attention %.4f away", kind, m, a)
		}
	}
	if tried == 0 {
		t.Error("no kind works on this computer")
	}
}
