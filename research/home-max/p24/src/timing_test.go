package main

import (
	"testing"
	"time"
)

func TestDelayTransitions(t *testing.T) {
	t0 := time.Now()
	s := &mediaState{start: t0, lastEnqueued: 40, checkpoint: -1, delayFirst: -1, acked: map[int64]bool{}}
	for i := 0; i < 21; i++ {
		d := 40
		if i > 1 {
			d += i - 1
		}
		mediaParseCompound(s, buildTestCastFeedback(2, 1, byte(i), uint16(d), false), t0.Add(time.Duration(100+i*4)*time.Millisecond), 1, 2, 100)
	}
	if s.firstCheckpointMS != 100 || s.maxCheckpointGapMS != 4 || s.checkpointJumps != 19 || len(s.checkpointJumpsFirst) != 16 || s.checkpointJumpsFirst[0] != (mediaCheckpointJump{frame: 2, elapsedMS: 108, from: 40, to: 41}) {
		t.Fatal(s.checkpointJumps, s.checkpointJumpsFirst)
	}
}
