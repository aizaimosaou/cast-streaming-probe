//go:build windows

package main

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

func startReference(delay int) (func(), error) {
	if referenceSoftwareOnly {
		evidence("reference", "none=true software_run_only=true")
		return func() {}, nil
	}
	freq := referenceFreqHz
	data := buildReferencePCM(freq)
	format := struct {
		Tag, Channels      uint16
		Rate, Bytes        uint32
		Align, Bits, Extra uint16
	}{1, 1, referenceSampleRate, referenceSampleRate * 2, 2, 16, 0}
	hdr := &struct {
		Data             *int16
		Length, Recorded uint32
		User             uintptr
		Flags, Loops     uint32
		Next, Reserved   uintptr
	}{Data: &data[0], Length: uint32(len(data) * 2)}
	var pin runtime.Pinner
	pin.Pin(&data[0])
	pin.Pin(hdr)
	lib := syscall.NewLazyDLL("winmm.dll")
	var h uintptr
	code, _, _ := lib.NewProc("waveOutOpen").Call(uintptr(unsafe.Pointer(&h)), 0xffffffff, uintptr(unsafe.Pointer(&format)), 0, 0, 0)
	if code != 0 {
		pin.Unpin()
		return nil, fmt.Errorf("waveOutOpen: %d", code)
	}
	closeOut := lib.NewProc("waveOutClose")
	reset, unprepare, write := lib.NewProc("waveOutReset"), lib.NewProc("waveOutUnprepareHeader"), lib.NewProc("waveOutWrite")
	code, _, _ = lib.NewProc("waveOutPrepareHeader").Call(h, uintptr(unsafe.Pointer(hdr)), unsafe.Sizeof(*hdr))
	if code != 0 {
		closeOut.Call(h)
		pin.Unpin()
		return nil, fmt.Errorf("waveOutPrepareHeader: %d", code)
	}
	stop := func() {
		reset.Call(h)
		unprepare.Call(h, uintptr(unsafe.Pointer(hdr)), unsafe.Sizeof(*hdr))
		closeOut.Call(h)
		pin.Unpin()
	}
	evidence("reference", "windows_waveout_hz=%d cast_hz=2000 markers=5 target_ms=%d", freq, delay)
	code, _, _ = write.Call(h, uintptr(unsafe.Pointer(hdr)), unsafe.Sizeof(*hdr))
	if code != 0 {
		stop()
		return nil, fmt.Errorf("waveOutWrite: %d", code)
	}
	return stop, nil
}
