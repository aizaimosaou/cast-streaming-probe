package main

// No-argument interactive wizard. The flag-driven CLI path in main.go is
// unchanged; this file only captures its raw evidence in memory, prints
// concise progress, and writes one report at the end.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	wizardVersion    = "0.2.0-rc3"
	wizardIssuesURL  = "https://github.com/aizaimosaou/cast-streaming-probe/issues"
	wizardPort       = 8009
	wizardBaselineMS = 400
)

var (
	wizardLog    *wizardState
	wizardDelays = []int{200, 100, 60, 50, 40, 20, 100}
)

type inputReader struct {
	lines chan string
	eof   chan struct{}
	done  chan struct{}
	once  sync.Once
}

func newInputReader(r io.Reader) *inputReader {
	ir := &inputReader{
		lines: make(chan string),
		eof:   make(chan struct{}),
		done:  make(chan struct{}),
	}
	go func() {
		reader := bufio.NewReader(r)
		for {
			text, err := reader.ReadString('\n')
			if len(text) > 0 {
				select {
				case ir.lines <- strings.TrimSpace(text):
				case <-ir.done:
					return
				}
			}
			if err != nil {
				close(ir.eof)
				return
			}
		}
	}()
	return ir
}

func (ir *inputReader) close() {
	ir.once.Do(func() { close(ir.done) })
}

func (ir *inputReader) closed() bool {
	select {
	case <-ir.eof:
		return true
	default:
		return false
	}
}

func (ir *inputReader) readLine(ctx context.Context) (string, bool) {
	select {
	case line := <-ir.lines:
		return line, true
	case <-ir.eof:
		return "", false
	case <-ir.done:
		return "", false
	case <-ctx.Done():
		return "", false
	}
}

type wizardRound struct {
	targetMS    int
	started     time.Time
	duration    time.Duration
	err         error
	diagnostic  string
	protocolOK  bool
	reportedMin int
	reportedMax int
	hearing     string
	raw         []string
}

type wizardState struct {
	path  string
	file  *os.File
	input *inputReader

	status   string
	model    string
	firmware string
	rounds   []*wizardRound

	current *wizardRound
	failed  bool
}

func runWizard() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	input := newInputReader(os.Stdin)
	defer input.close()

	fmt.Println("Cast Streaming Probe", wizardVersion, "| No data will be uploaded.")
	fmt.Println("Lower the speaker volume first. This interrupts playback and plays a steady tone for 10 seconds per round.")
	var ip net.IP
	for {
		target, ok := promptInput(ctx, input, "Speaker LAN IPv4 (blank to cancel): ")
		if !ok {
			fmt.Println("Canceled.")
			return 1
		}
		if target == "" {
			fmt.Println("Canceled.")
			return 0
		}
		ip = net.ParseIP(target).To4()
		if ip != nil && (ip.IsPrivate() || ip.IsLoopback()) && !strings.Contains(target, ":") {
			break
		}
		fmt.Println("Enter a private IPv4 address or 127.0.0.1.")
	}
	name := "probe-report-" + time.Now().Format("20060102-150405") + ".txt"
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fmt.Println("Cannot reserve a new report file in the current directory:", name)
		promptInput(ctx, input, "Extract to a writable folder and try again. Press Enter to close.")
		return 2
	}
	w := &wizardState{
		path:  name,
		file:  file,
		input: input,

		status:   "stopped",
		model:    "skipped",
		firmware: "skipped",
	}
	logMu.Lock()
	wizardLog = w
	logMu.Unlock()
	defer func() {
		logMu.Lock()
		if wizardLog == w {
			wizardLog = nil
		}
		logMu.Unlock()
	}()

	baseline := w.runRound(ctx, ip, wizardBaselineMS)
	if ctx.Err() != nil {
		return w.finish(ctx, "interrupted", 1)
	}
	if baseline.err != nil {
		w.failed = true
		fmt.Println("Baseline protocol failed. Stopping.")
		return w.finish(ctx, "stopped", w.exitCode())
	}
	if !w.askHearing(ctx, baseline) {
		if ctx.Err() != nil {
			return w.finish(ctx, "interrupted", 1)
		}
		return w.finish(ctx, "stopped", w.exitCode())
	}
	if baseline.hearing == "silent" {
		w.failed = true
		fmt.Println("Baseline was not audible. Stopping.")
		return w.finish(ctx, "stopped", w.exitCode())
	}

	line, ok := w.prompt(ctx, "Continue with 200, 100, 60, 50, 40, 20, 100 ms? [y/N]: ")
	if !ok {
		if ctx.Err() != nil {
			return w.finish(ctx, "interrupted", 1)
		}
		return w.finish(ctx, "stopped", w.exitCode())
	}
	if !strings.EqualFold(line, "y") {
		return w.finish(ctx, "completed", w.exitCode())
	}

	for i, targetMS := range wizardDelays {
		if ctx.Err() != nil {
			return w.finish(ctx, "interrupted", 1)
		}
		select {
		case <-ctx.Done():
			return w.finish(ctx, "interrupted", 1)
		case <-time.After(time.Second):
		}
		round := w.runRound(ctx, ip, targetMS)
		if ctx.Err() != nil {
			return w.finish(ctx, "interrupted", 1)
		}
		if round.err != nil {
			w.failed = true
			if !wizardCanContinue(round.err) {
				fmt.Println("Connection or setup failed. Stopping.")
				return w.finish(ctx, "stopped", w.exitCode())
			}
			if i+1 < len(wizardDelays) {
				fmt.Println("Continuing to the next target. Ctrl+C stops the test.")
			}
		} else if !w.askHearing(ctx, round) {
			if ctx.Err() != nil {
				return w.finish(ctx, "interrupted", 1)
			}
			return w.finish(ctx, "stopped", w.exitCode())
		}

	}
	return w.finish(ctx, "completed", w.exitCode())
}

func promptInput(ctx context.Context, input *inputReader, text string) (string, bool) {
	fmt.Print(text)
	line, ok := input.readLine(ctx)
	if !ok {
		fmt.Println()
	}
	return strings.TrimSpace(line), ok
}

func (w *wizardState) prompt(ctx context.Context, text string) (string, bool) {
	return promptInput(ctx, w.input, text)
}

func (w *wizardState) runRound(ctx context.Context, ip net.IP, targetMS int) *wizardRound {
	round := &wizardRound{
		targetMS:    targetMS,
		started:     time.Now(),
		reportedMin: -1,
		reportedMax: -1,
		hearing:     "not_asked",
	}
	fmt.Printf("\nRound %d: target %d ms\n", len(w.rounds)+1, targetMS)
	logMu.Lock()
	w.current = round
	logMu.Unlock()

	evidence("start", "run=%d delay_ms=%d adaptive=false development_root=false sr=%s sr_interval_ms=%d",
		len(w.rounds)+1, targetMS, *srMode, *srInterval)
	err := run(ctx, ip, wizardPort, targetMS, false, "")

	if err != nil {
		round.err = err
		reportFailure(err)
	} else {
		round.protocolOK = true
		evidence("result", "ok protocol_only=true")
	}
	round.duration = time.Since(round.started)
	if err != nil {
		round.diagnostic = diagnosticFields(err)
	}

	logMu.Lock()
	w.current = nil
	logMu.Unlock()
	w.rounds = append(w.rounds, round)
	return round
}

func (w *wizardState) askHearing(ctx context.Context, round *wizardRound) bool {
	fmt.Println("Listening check: 1 clear  2 missing  3 distorted  4 silent  5 unsure")
	for {
		line, ok := w.prompt(ctx, "Hearing [1-5, S to stop]: ")
		if !ok {
			round.hearing = "skipped"
			return false
		}
		switch line {
		case "s", "S":
			round.hearing = "skipped"
			return false
		case "1":
			round.hearing = "clear"
			return true
		case "2":
			round.hearing = "missing"
			return true
		case "3":
			round.hearing = "distorted"
			return true
		case "4":
			round.hearing = "silent"
			return true
		case "5":
			round.hearing = "unsure"
			return true
		default:
			fmt.Println("Enter a number from 1 to 5.")
		}
	}
}

func (w *wizardState) askDeviceInfo(ctx context.Context) {
	fmt.Println("Optional speaker details for the report.")
	fmt.Println("Do not enter serial numbers, email addresses, or other private information.")
	for {
		line, ok := w.prompt(ctx, "Speaker model (Enter to skip): ")
		if !ok {
			return
		}
		if line == "" {
			w.model = "skipped"
			break
		}
		if !wizardSafeModel(line) {
			fmt.Println("Use letters, digits, space, dot, underscore or hyphen (up to 64 characters).")
			continue
		}
		w.model = line
		break
	}
	for {
		line, ok := w.prompt(ctx, "Firmware version, digits and dots only (Enter to skip): ")
		if !ok {
			return
		}
		if line == "" {
			w.firmware = "skipped"
			break
		}
		if !wizardSafeFirmware(line) {
			fmt.Println("Use digits and dots only (up to 32 characters).")
			continue
		}
		w.firmware = line
		break
	}
}

func wizardSafeModel(value string) bool {
	if len(value) == 0 || len(value) > 64 || net.ParseIP(value) != nil {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == ' ', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func wizardSafeFirmware(value string) bool {
	if len(value) == 0 || len(value) > 32 || net.ParseIP(value) != nil || strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") || strings.Contains(value, "..") {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

func wizardCanContinue(err error) bool {
	var diagnostic *diagError
	if !errors.As(err, &diagnostic) {
		return false
	}
	if diagnostic.reason == diagRoundTimeout {
		return diagnostic.phase == "negotiation" || diagnostic.phase == "media"
	}
	switch diagnostic.stage {
	case errSessOffer.Error(), errSessAnswer.Error(), errSessInvalid.Error(), errSessMedia.Error():
		return true
	}
	return strings.HasPrefix(diagnostic.stage, "media: ")
}

func (w *wizardState) exitCode() int {
	if w.failed {
		return 1
	}
	return 0
}

func (w *wizardState) captureLocked(event, line string) {

	round := w.current
	if round != nil {
		round.raw = append(round.raw, line)
		if event == "media_rtcp" {
			if value := wizardFieldInt(line, "delay_min_ms="); value >= 0 {
				round.reportedMin = value
			}
			if value := wizardFieldInt(line, "delay_max_ms="); value >= 0 {
				round.reportedMax = value
			}
		}
	}
	switch event {
	case "connected":
		fmt.Println("[PASS] connect")
	case "device_auth":
		fmt.Println("[PASS] device auth")
	case "app_launched":
		fmt.Println("[PASS] launch")
	case "answer":
		fmt.Println("[PASS] answer")
	case "send_complete":
		fmt.Println("[PASS] media sent")
	case "media_rtcp":
		if round != nil {
			if round.reportedMin < 0 {
				fmt.Println("[FAIL] No receiver feedback")
			} else {
				fmt.Printf("[PASS] Receiver reports %d to %d ms\n", round.reportedMin, round.reportedMax)
			}
		}
	case "heartbeat":
		if wizardFieldInt(line, "pongs=") > 0 {
			fmt.Println("[PASS] Heartbeat")
		} else {
			fmt.Println("[FAIL] Heartbeat")
		}
	case "result":
		if strings.HasPrefix(line, "result ok") {
			fmt.Println("[PASS] protocol")
		}
	case "diagnostic":
		fmt.Println("[FAIL]", strings.TrimPrefix(line, "diagnostic "))
	}
}

func wizardFieldInt(line, key string) int {
	for _, field := range strings.Fields(line) {
		if strings.HasPrefix(field, key) {
			value, err := strconv.Atoi(strings.TrimPrefix(field, key))
			if err == nil {
				return value
			}
		}
	}
	return -1
}

func (w *wizardState) finish(ctx context.Context, status string, exitCode int) int {
	w.status = status

	if ctx.Err() == nil && !w.input.closed() {
		w.askDeviceInfo(ctx)
	}
	if ctx.Err() != nil {
		w.status = "interrupted"
		exitCode = 1
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Cast Streaming Probe %s | %s/%s | %s\nSpeaker: %s   Firmware: %s\n", wizardVersion, runtime.GOOS, runtime.GOARCH, w.status, w.model, w.firmware)
	b.WriteString("\nSummary (milliseconds)\nTarget   Reported    Protocol   Hearing       Duration\n")
	lowest := 0
	for _, r := range w.rounds {
		if r.protocolOK && r.hearing == "clear" && (lowest == 0 || r.targetMS < lowest) {
			lowest = r.targetMS
		}
		reported := "n/a"
		if r.reportedMin >= 0 {
			reported = strconv.Itoa(r.reportedMin)
			if r.reportedMax != r.reportedMin {
				reported += "-" + strconv.Itoa(r.reportedMax)
			}
		}
		protocol := "FAIL"
		if r.protocolOK {
			protocol = "PASS"
		}
		fmt.Fprintf(&b, "%-8d %-11s %-10s %-13s %d\n", r.targetMS, reported, protocol, r.hearing, r.duration.Milliseconds())
	}
	if lowest > 0 {
		fmt.Fprintf(&b, "Lowest clear requested target: %d ms (listening response)\n", lowest)
	} else {
		b.WriteString("Lowest clear requested target: not established\n")
	}
	b.WriteString("Acoustic latency: NOT MEASURED\n")
	fmt.Println()
	fmt.Print(b.String())
	b.WriteString("\nDiagnostics\n")
	for _, r := range w.rounds {
		for _, line := range r.raw {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	_, err := w.file.WriteString(b.String())
	closeErr := w.file.Close()
	if err != nil || closeErr != nil {
		fmt.Println("Could not save the complete report.")
		exitCode = 2
	} else {
		path, _ := filepath.Abs(w.path)
		fmt.Println("Report file:", path)
		fmt.Println("Review the text before sharing. No data uploaded.")
		fmt.Println("Project issues:", wizardIssuesURL)
	}
	if ctx.Err() == nil && !w.input.closed() {
		w.prompt(ctx, "Press Enter to close.")
	}
	return exitCode
}
