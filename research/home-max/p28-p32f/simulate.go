package main

import (
	"flag"
	"fmt"
	"math"
	"sort"
)

func median(x []float64) float64 {
	sort.Float64s(x)
	return (x[len(x)/2] + x[(len(x)-1)/2]) / 2
}
func forecast(h [][2]int, t int) int {
	h = h[max(0, len(h)-7):]
	var slopes, predictions []float64
	for i, a := range h {
		for _, b := range h[i+1:] {
			d := b[0] - a[0]
			if d >= 30000 {
				slopes = append(slopes, float64((b[1]-b[0])-(a[1]-a[0]))/float64(d))
			}
		}
	}
	slope := 0.0
	if len(slopes) > 0 {
		slope = min(.00065, max(-.00065, median(slopes)))
	}
	for _, a := range h[max(0, len(h)-5):] {
		predictions = append(predictions, float64(a[1]-a[0])+slope*float64(t-a[0]))
	}
	return t + int(math.Round(median(predictions)))
}
func onset(pcm []float64, pos int) bool {
	for j := pos - 480; j < pos+480; j += 96 {
		if j < 384 {
			continue
		}
		a, b := 0., 0.
		for _, v := range pcm[j : j+96] {
			a += v * v
		}
		for _, v := range pcm[j-384 : j] {
			b += v * v
		}
		if a > .24 && a > 2*b {
			return true
		}
	}
	return false
}

type feedback struct{ at, frame, stamp int }

func main() {
	scenario := flag.String("case", "mixed", "period_off, period_on, mixed or mixed_attacks")
	flag.Parse()
	drift, budget := 30, 13
	switch *scenario {
	case "period_off":
		drift = -30
		budget = 0
	case "period_on":
		drift = -30
	case "mixed", "mixed_attacks":
	default:
		panic("unknown case")
	}
	const n = 360000
	pcm := make([]float64, (n+256)*480+720)
	for i := 48000; i < len(pcm); i++ {
		t := float64(i) / 48000
		pcm[i] = .08*math.Sin(2*math.Pi*330*t) + .05*math.Sin(2*math.Pi*550*t) + .04*math.Sin(2*math.Pi*(200*t+17*t*t))
	}
	marksK(pcm)
	if *scenario == "mixed_attacks" {
		for k := 48000; k+720 < len(pcm); k += 3984 {
			for j := 0; j < 720; j++ {
				pcm[k+j] += .6 * math.Exp(-float64(j)/120) * math.Sin(2*math.Pi*1730*float64(j)/48000)
			}
		}
	}
	var triggers []int
	for k := 0; k < 60; k++ {
		a := 58380 + k*(60050+drift)
		if a < n*10 {
			triggers = append(triggers, a)
		}
		b := 58380 + 59950 + 120050*(k/2) + k*drift
		if k%2 == 1 && b < n*10 {
			triggers = append(triggers, b)
		}
	}
	sort.Ints(triggers)
	var pending []feedback
	rx := map[int]int{}
	sent := make([]int, n)
	var hist [][2]int
	var heads, pred [2]int
	var lag, recovered []int
	high, lastAck, scan, missing := 0, 0, 150, 0
	peak, goal, due, reference, margin := 0, 0, 0, 0, 0
	used, phase, prev, hold, recent := 0, 0, -1, 0, 0
	over := false
	empty, worst, end, last := 0, 0, 68, -1
	ix, next, covered := 0, 0, 0
	for i := 0; i < n && i*480+used+480 <= 480*n; i++ {
		t := i*10 + used/48
		if i >= 100 {
			t += 30
		}
		sent[i] = t
		for len(pending) > 0 && pending[0].at <= t {
			e := pending[0]
			pending = pending[1:]
			rx[e.frame] = e.stamp
			if e.frame > high {
				high = e.frame
				lastAck = t
			}
		}
		delta := 0
		fast := false
		if high >= 260 {
			if margin == 0 {
				var pre, post []int
				for k := 10; k < 90; k++ {
					pre = append(pre, rx[k]-10*k-rx[0]+30)
				}
				for k := 160; k < 260; k++ {
					if v, ok := rx[k]; ok {
						post = append(post, v-10*k)
					}
				}
				sort.Ints(pre)
				sort.Ints(post)
				reference = post[len(post)/2]
				start := 81 - max(reference-rx[0], pre[len(pre)/2])
				margin = max(5, 55-start)
			}
			for scan <= high {
				k := scan
				v, ok := rx[k]
				if !ok && missing == 0 {
					missing = i
				}
				if !ok && i-missing < 18 {
					break
				}
				scan++
				if !ok {
					continue
				}
				missing = 0
				res := v - 10*k - reference
				if res-38 > peak {
					peak = res - 38
					if due == 0 {
						due = t + 300
					}
				}
				prior, exists := rx[k-1]
				gap := v - prior
				dt := sent[k] - sent[k-1]
				if !exists || gap < 35 || gap > 135 || dt > 25 && (len(hist) == 0 || gap-dt < 15) {
					continue
				}
				when := 10*k + res + 30
				if len(hist) == 0 {
					if when < 58050 || when > 58650 {
						continue
					}
					hist = append(hist, [2]int{when, when})
					heads = [2]int{when + 60050, when + 59950}
					pred = heads
				} else {
					best, dist := -1, 81
					for j, p := range pred {
						d := max(p-when, when-p)
						if d < dist {
							best, dist = j, d
						}
					}
					if best >= 0 && heads[best] > hist[len(hist)-1][0] {
						hist = append(hist, [2]int{heads[best], when})
						for j, u := range heads {
							if pred[j]-t > 1000 {
								pred[j] = forecast(hist, u)
							}
						}
					}
				}
			}
			if due != 0 && t >= due {
				if peak-margin >= goal+3 {
					goal = peak - margin
				}
				due = 0
			}
			center := 58350
			if len(hist) > 0 {
				for j, span := range [2]int{60050, 120050} {
					for pred[j]+300 < t {
						heads[j] += span
						pred[j] = forecast(hist, heads[j])
					}
				}
				center = min(pred[0], pred[1])
				if t <= hist[0][0]+300 {
					center = hist[0][0]
				}
			}
			reserve, lead := 0, 50
			if i-recent < 100 {
				lead = 110
			}
			if t >= center-160-budget*lead && t <= center+300 {
				reserve = budget
			}
			delta = (goal-reserve)*48 - used
			fast = delta > 384 && reserve == 0 && used >= 0
			if delta > 0 && (t-lastAck > 180 || high < i-20) {
				delta = 0
			}
		}
		arrival := t + 2
		for ix < len(triggers) && t >= triggers[ix] {
			ix++
		}
		if ix < len(triggers) && t >= triggers[ix]-50 {
			arrival = max(arrival, triggers[ix])
		}
		for next < len(triggers) && t >= triggers[next]-50 {
			if goal*48-used >= max(1, budget-1)*48 {
				covered++
			}
			next++
		}
		offset := t % 600000
		if drift > 0 {
			for _, b := range [][2]int{{90000, 85}, {190000, 135}, {350000, 760}} {
				if offset >= b[0] && offset < b[0]+b[1] {
					arrival = max(arrival, t-offset+b[0]+b[1])
				}
			}
			if offset >= 350000 && offset < 350760 {
				slot := (offset - 350000) / 10
				if slot >= 72 {
					arrival = t + 2
				} else {
					arrival += 16
					if slot >= 8 {
						arrival += 10 * (1 + (slot-8)/4 + t/600000)
					}
				}
			}
		}
		at := arrival + 6
		if drift > 0 && offset >= 445000 && offset < 446000 {
			at = t - offset + 446010
		}
		if i%97 == 0 {
			at += 45
		}
		pending = append(pending, feedback{at, i, arrival})
		for j := len(pending) - 1; j > 0 && pending[j].at < pending[j-1].at; j-- {
			pending[j-1], pending[j] = pending[j], pending[j-1]
		}
		gap := max(0, arrival-end)
		empty += gap
		worst = max(worst, gap)
		end += gap + 10
		if gap > 500 {
			last = t
		}
		debt := empty - used/48
		if last >= 0 && debt <= 7 {
			recovered = append(recovered, t-last)
			last = -1
		}
		lag = append(lag, debt)
		pos := i*480 + used
		block := pcm[:pos+480]
		if onset(block, pos) {
			recent = i
		}
		active := delta != 0
		if active && prev >= 0 {
			if recent == i {
				hold = 3
			}
			if hold > 0 {
				hold--
				active = false
				pos = min(pos, prev+480)
			}
		}
		_, prev = mixI(block, pos, prev, active || over, !active)
		over = active
		if active {
			phase += 48
			if fast {
				phase += 48
			}
			used += min(phase/5, max(-phase/5, delta))
			phase %= 5
		}
	}
	sort.Ints(lag)
	fmt.Println(*scenario, "frames", len(lag), "coverage", covered, next, "empty_ms", empty, "worst_ms", worst, "added_p95_ms", lag[len(lag)*95/100], "recovery_ms", recovered)
}
