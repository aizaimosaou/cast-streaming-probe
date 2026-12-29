package main

import "math"

func marksK(pcm []float64) {
	const (
		sampleRate = 48000.0
		markerLen  = 960
		halfLen    = markerLen / 2
		step       = 24000
		first      = 72000
		chips      = 16
		chipLen    = 60
		f0         = 1600.0
		f1         = 3200.0
		duration   = 0.02
		amplitude  = 0.32
	)

	for center, index := first, 0; center-halfLen >= 0 && center+halfLen <= len(pcm); center, index = center+step, index+1 {
		state := uint32(index+1) * 2654435761
		for chip := 0; chip < chips; chip++ {
			state = state*1664525 + 1013904223
			sign := -1.0
			if state&0x80000000 != 0 {
				sign = 1.0
			}
			base := chip * chipLen
			for j := 0; j < chipLen; j++ {
				n := base + j
				t := float64(n) / sampleRate
				phase := 2 * math.Pi * (f0*t + 0.5*(f1-f0)*t*t/duration)
				window := 0.5 * (1 - math.Cos(2*math.Pi*float64(n)/float64(markerLen-1)))
				pcm[center-halfLen+n] += amplitude * window * math.Sin(phase) * sign
			}
		}
	}
}
