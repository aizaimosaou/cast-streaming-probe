package main

import (
	"encoding/binary"
	"testing"
)

func TestBuildReferencePCM(t *testing.T) {
	pcm := buildReferencePCM(referenceFreqHz)
	wantLen := referenceSampleRate * referenceDurationS
	if len(pcm) != wantLen {
		t.Fatalf("len(pcm)=%d, want %d", len(pcm), wantLen)
	}
	for i := 1; i <= 5; i++ {
		base := i*2*referenceSampleRate + referenceLookahead
		var peak int16
		for j := 0; j < referencePulseLen; j++ {
			v := pcm[base+j]
			if v < 0 {
				v = -v
			}
			if v > peak {
				peak = v
			}
		}
		if peak < 3000 {
			t.Fatalf("marker %d peak=%d, want >= 3000", i, peak)
		}
		if pcm[base-1] != 0 || pcm[base+referencePulseLen] != 0 {
			t.Fatalf("marker %d leaks outside pulse window", i)
		}
	}
}

func TestBuildReferenceWAV(t *testing.T) {
	wav := buildReferenceWAV(referenceFreqHz)
	wantBytes := 44 + referenceSampleRate*referenceDurationS*2
	if len(wav) != wantBytes {
		t.Fatalf("len(wav)=%d, want %d", len(wav), wantBytes)
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[36:40]) != "data" {
		t.Fatalf("invalid WAV header markers")
	}
	if sr := binary.LittleEndian.Uint32(wav[24:28]); sr != referenceSampleRate {
		t.Fatalf("sample rate=%d, want %d", sr, referenceSampleRate)
	}
	if dataSize := binary.LittleEndian.Uint32(wav[40:44]); int(dataSize) != referenceSampleRate*referenceDurationS*2 {
		t.Fatalf("data size=%d, want %d", dataSize, referenceSampleRate*referenceDurationS*2)
	}
}
