//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func findLocalAudioPlayer() (string, []string) {
	if runtime.GOOS == "darwin" {
		if p, err := exec.LookPath("afplay"); err == nil {
			return p, nil
		}
		return "", nil
	}
	for _, cand := range []struct {
		name string
		args []string
	}{
		{"paplay", nil},
		{"pw-play", nil},
		{"aplay", []string{"-q"}},
	} {
		if p, err := exec.LookPath(cand.name); err == nil {
			return p, cand.args
		}
	}
	return "", nil
}

func startReference(delay int) (func(), error) {
	if continuousReference && continuousReferenceIndex > 0 {
		return func() {}, waitContinuousReferenceSlot()
	}
	if referenceSoftwareOnly {
		if continuousReference {
			continuousReferenceStarted()
		}
		evidence("reference", "none=true software_run_only=true")
		return func() {}, nil
	}
	player, baseArgs := findLocalAudioPlayer()
	if player == "" {
		if continuousReference {
			return nil, fmt.Errorf("continuous reference player unavailable")
		}
		fmt.Fprintln(os.Stderr, "Note: no local audio player (afplay/paplay/pw-play/aplay) found; continuing without local PC reference.")
		evidence("reference", "none=true player=unavailable")
		return func() {}, nil
	}
	tmp, err := os.CreateTemp("", "homemax-ref-*.wav")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	var wav []byte
	if continuousReference {
		wav = buildContinuousReferenceWAV(referenceFreqHz, continuousReferenceRounds)
	} else {
		wav = buildReferenceWAV(referenceFreqHz)
	}
	if _, err := tmp.Write(wav); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	args := append(append([]string{}, baseArgs...), tmpPath)
	cmd := exec.Command(player, args...)
	if err := cmd.Start(); err != nil {
		_ = os.Remove(tmpPath)
		if continuousReference {
			return nil, err
		}
		fmt.Fprintf(os.Stderr, "Note: failed to start local audio player %s (%v); continuing without local PC reference.\n", filepath.Base(player), err)
		evidence("reference", "none=true player_start_failed=%s", filepath.Base(player))
		return func() {}, nil
	}
	evidence("reference", "player=%s hz=%d cast_hz=2000 markers=5 target_ms=%d", filepath.Base(player), referenceFreqHz, delay)
	stop := func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		_ = os.Remove(tmpPath)
	}
	if continuousReference {
		continuousReferenceStarted()
		continuousReferenceStop = stop
		return func() {}, nil
	}
	return stop, nil
}
