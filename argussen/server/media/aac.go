package media

var adtsRates = [16]int64{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

func adtsLen(b []byte) int { return int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5])>>5 }

// ValidADTS: sound the players can use – a known sample rate and channel layout, and a frame length that fits.
func ValidADTS(a []byte) bool {
	if len(a) <= 7 || len(a) > 60000 || a[0] != 0xff || a[1]&0xf0 != 0xf0 { // the PES length has 16 bits
		return false
	}
	channels := a[2]&1<<2 | a[3]>>6
	return adtsRates[a[2]>>2&0x0f] != 0 && channels != 0 && adtsLen(a) > 7 && adtsLen(a) <= len(a)
}

// adtsFrames calls fn for each AAC frame in a (without its header) with its length in time (90 kHz).
func adtsFrames(a []byte, fn func(raw []byte, dur int64)) {
	for len(a) > 7 && ValidADTS(a) {
		n, head := adtsLen(a), 7
		if a[1]&1 == 0 { // with a check sum
			head = 9
		}
		if n > head {
			fn(a[head:n], int64(a[6]&3+1)*1024*90000/adtsRates[a[2]>>2&0x0f])
		}
		a = a[n:]
	}
}

// Clock turns a Reolink camera's own clock (microseconds, 32 bits) into even 90 kHz times.
type Clock struct {
	pts, step int64
	last      uint32
	have      bool
	apts      int64 // the sound's next time
	ahave     bool
}

// Video: the time of the next picture. Jumps in the camera's clock (>5 s, or backwards) are smoothed to a normal
// interval, so the recording does not get gaps or go backwards.
func (c *Clock) Video(micros uint32) int64 {
	if !c.have {
		c.pts, c.step = 90000, 6000
	} else {
		if d := int64(micros - c.last); d > 0 && d <= 5_000_000 { // uint32 subtraction handles overflow (every ~71 minutes)
			c.step = d * 9 / 100 // µs → 90 kHz
		}
		c.pts += c.step
	}
	c.last, c.have = micros, true
	return c.pts
}

// Audio: the time of the next sound. Reolink gives it none, so it follows the video's clock: it moves on by the length
// of the sound, and if that drifts more than half a second from the video, it starts again at the video's time.
func (c *Clock) Audio(adts []byte) int64 {
	if !c.ahave || c.apts < c.pts-45000 || c.apts > c.pts+45000 {
		c.apts, c.ahave = c.pts, true
	}
	t := c.apts
	adtsFrames(adts, func(_ []byte, dur int64) { c.apts += dur })
	return t
}
