package main

import "math"

func mixI(pcm []float64, pos, prev int, overlap, finish bool) ([]int16, int) {
	first := pos
	if !finish && overlap && prev >= 0 {
		maxShift := 480
		if pos < maxShift {
			maxShift = pos
		}
		bestShift := 0
		bestErr := math.Inf(1)
		for shift := 0; shift <= maxShift; shift++ {
			start := pos - shift
			var err float64
			for i := 0; i < 240; i += 3 {
				d := pcm[start+i] - pcm[prev+480+i]
				err += d * d
			}
			if err < bestErr {
				bestErr = err
				bestShift = shift
			}
		}
		first = pos - bestShift
	}

	out := make([]int16, 960)
	for i := 0; i < 480; i++ {
		v := pcm[first+i]
		if overlap && prev >= 0 && i < 240 {
			w := 0.5 * (1 - math.Cos(math.Pi*float64(i)/239))
			v = pcm[prev+480+i]*(1-w) + v*w
		}
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		s := int16(math.Round(v * 32767))
		out[2*i] = s
		out[2*i+1] = s
	}
	return out, first
}
