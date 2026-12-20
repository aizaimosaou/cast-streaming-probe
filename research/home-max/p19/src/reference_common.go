package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

const (
	referenceSampleRate = 48000
	referenceDurationS  = 12
	referencePeriodS    = 16
	referenceFreqHz     = 1300
	referencePulseLen   = 576
	referenceLookahead  = 312
	referenceAmp        = 4500.0
)

var referenceSoftwareOnly bool
var continuousReference bool
var continuousReferenceRounds int
var continuousReferenceBase time.Time
var continuousReferenceIndex int
var continuousReferenceStop func()

func continuousReferenceStarted() {
	continuousReferenceBase = time.Now()
	continuousReferenceIndex = 1
}

func waitContinuousReferenceSlot() error {
	target := continuousReferenceBase.Add(time.Duration(continuousReferenceIndex) * referencePeriodS * time.Second)
	if !time.Now().Before(target) {
		return fmt.Errorf("continuous reference missed 16s slot %d", continuousReferenceIndex)
	}
	continuousReferenceIndex++
	time.Sleep(time.Until(target))
	return nil
}

func cleanupContinuousReference() {
	if continuousReferenceStop != nil {
		continuousReferenceStop()
		continuousReferenceStop = nil
	}
	continuousReferenceBase = time.Time{}
	continuousReferenceIndex = 0
}

func buildReferencePCM(freq int) []int16 {
	data := make([]int16, referenceSampleRate*referenceDurationS)
	for i := 1; i <= 5; i++ {
		base := i*2*referenceSampleRate + referenceLookahead
		for j := 0; j < referencePulseLen; j++ {
			t := float64(j)
			w := math.Sin(math.Pi * t / referencePulseLen)
			v := referenceAmp * w * w * math.Sin(2*math.Pi*float64(freq)*t/referenceSampleRate)
			data[base+j] = int16(math.Round(v))
		}
	}
	return data
}

func buildReferenceWAV(freq int) []byte {
	return encodeReferenceWAV(buildReferencePCM(freq))
}

func buildContinuousReferenceWAV(freq, rounds int) []byte {
	pcm := buildReferencePCM(freq)
	segment := referenceSampleRate * referencePeriodS
	all := make([]int16, (rounds-1)*segment+len(pcm))
	for i := 0; i < rounds; i++ {
		copy(all[i*segment:], pcm)
	}
	return encodeReferenceWAV(all)
}

func encodeReferenceWAV(pcm []int16) []byte {
	dataBytes := len(pcm) * 2
	wav := make([]byte, 44+dataBytes)
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(36+dataBytes))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(wav[22:24], 1) // mono
	binary.LittleEndian.PutUint32(wav[24:28], referenceSampleRate)
	binary.LittleEndian.PutUint32(wav[28:32], referenceSampleRate*2)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(dataBytes))
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(wav[44+i*2:46+i*2], uint16(s))
	}
	return wav
}
