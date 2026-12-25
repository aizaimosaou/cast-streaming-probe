package main

import (
	"bufio"
	"flag"
	"fmt"
)

var mode26 = flag.String("p26", "", "observe, auto or dose")
var dose26 = flag.Int("dose", 0, "fixed 10ms silent frame count at source frame 825")

type control26 struct {
	mode                           string
	high                           float64
	target, early, sr              int
	cutoff, remaining, last, quiet int
	source                         []int
	inverse                        map[uint32]int64
	log                            *bufio.Writer
	err                            error
}

func (c *control26) record(action string, src int, ns int64, before float64) {
	if c.err == nil {
		_, c.err = fmt.Fprintf(c.log, "%s,%d,%d,%.6f,%.6f\n", action, src, ns, before, c.high)
	}
}

func (c *control26) observe(src, value int, ns int64) {
	if src < 150 || src < c.cutoff || ns < int64(1500+c.early)*1000000 {
		return
	}
	sr := c.sr
	if *delayedSR && src < 1000 {sr=0}
	candidate := float64(value+c.target-c.early-sr) + 14.829916
	if candidate > c.high {
		before := c.high
		c.high = candidate
		c.record("peak", src, ns, before)
	}
}

func (c *control26) skip(src int, packet []byte, ns int64) bool {
	if string(packet) == "\xf4\xff\xfe" {
		c.quiet++
	} else {
		c.quiet = 0
	}
	if c.mode == "observe" {
		return false
	}
	if c.mode == "dose" && src == 825 {
		c.remaining = *dose26
	}
	if c.mode == "auto" && src >= 900 && src%50 == 25 && src-c.last >= 100 && c.high > 55 {
		c.remaining = int((c.high - 35) / 10)
		if c.remaining > 4 {
			c.remaining = 4
		}
	}
	if c.remaining == 0 {
		return false
	}
	if c.quiet < 6 {
		c.record("blocked", src, ns, c.high)
		c.remaining = 0
		return false
	}
	before := c.high
	c.high -= 10
	c.remaining--
	c.cutoff = src + 1
	c.last = src
	c.record("skip", src, ns, before)
	return true
}
