package main

import (
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed sine.opuspack
var tones []byte

//go:embed pulse.opuspack
var clicks []byte
var clickMode = flag.Bool("clicks", false, "400/100 ms relative timing clicks with local PC reference (1300 Hz)")
var clickDelays = flag.String("click-delays", "", "comma-separated target ms for -clicks (default 400,100)")

//go:embed cast.der
var castDER []byte

//go:embed eureka.der
var eurekaDER []byte
var castRoots = [][]byte{castDER, eurekaDER}
var logFile *os.File
var logMu sync.Mutex

func evidence(event, format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	line := event + " " + fmt.Sprintf(format, args...)
	if wizardLog != nil {
		wizardLog.captureLocked(event, line)
		return
	}
	fmt.Println(line)
	if logFile != nil {
		fmt.Fprintln(logFile, line)
	}
}

type packet struct {
	src, dst, ns string
	data         []byte
	binary       bool
}

var malformed = errors.New("invalid Cast message")

func writePacket(c net.Conn, p packet) error {
	b := []byte{0, 0, 0, 0, 8, 0}
	field := func(tag byte, v []byte) {
		b = append(b, tag)
		b = binary.AppendUvarint(b, uint64(len(v)))
		b = append(b, v...)
	}
	field(18, []byte(p.src))
	field(26, []byte(p.dst))
	field(34, []byte(p.ns))
	if p.binary {
		b = append(b, 40, 1)
		field(58, p.data)
	} else {
		b = append(b, 40, 0)
		field(50, p.data)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)-4))
	_, err := c.Write(b)
	return err
}
func readPacket(c net.Conn) (packet, error) {
	var p packet
	var n uint32
	if err := binary.Read(c, binary.BigEndian, &n); err != nil {
		return p, err
	}
	if n == 0 || n > 65536 {
		return p, malformed
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(c, b); err != nil {
		return p, err
	}
	for len(b) > 0 {
		tag, k := binary.Uvarint(b)
		if k <= 0 {
			return p, malformed
		}
		b = b[k:]
		val, k := binary.Uvarint(b)
		if k <= 0 {
			return p, malformed
		}
		b = b[k:]
		switch tag & 7 {
		case 0:
			if tag == 40 {
				p.binary = val == 1
			}
		case 2:
			if val > uint64(len(b)) {
				return p, malformed
			}
			v := b[:val]
			b = b[val:]
			switch tag {
			case 18:
				p.src = string(v)
			case 26:
				p.dst = string(v)
			case 34:
				p.ns = string(v)
			case 50, 58:
				p.data = v
			}
		default:
			return p, malformed
		}
	}
	return p, nil
}

var srMode = flag.String("sr", "on", "send RTCP Sender Reports: on or off")
var srInterval = flag.Int("sr-interval", 500, "Sender Report interval in milliseconds (20..30000, SR on only)")

func main() {
	if len(os.Args) == 1 {
		os.Exit(runWizard())
	}
	target := flag.String("ip", "", "private IPv4 address of your Cast speaker")
	port := flag.Int("port", 8009, "Cast port")
	matrix := flag.Bool("matrix", false, "run 400, 200, 100, 60, 50, 40, 20, 100 ms in separate sessions")
	delay := flag.Int("delay", 400, "target ms: 400, 200, 100, 60, 50, 40, 30, 20, 15, 10, 5 or diagnostic 0")
	continuousRef := flag.Bool("continuous-reference", false, "use one continuous local reference WAV for -clicks")
	adaptive := flag.Bool("request-adaptive-ext", false, "request adaptive playout delay in the audio offer")
	root := flag.String("dev-root", "", "public test CA PEM for software receiver only")
	report := flag.String("evidence", "", "create a new sanitized report file")
	frameMS := flag.Int("frame-ms", 20, "Opus frame duration in ms: 10 or 20")
	opusPackPath := flag.String("opuspack", "", "optional external .opuspack file path")
	flag.Parse()
	switch *frameMS {
	case 20:
		mediaRTPStep = 960
		mediaFrameInterval = 20 * time.Millisecond
	case 10:
		mediaRTPStep = 480
		mediaFrameInterval = 10 * time.Millisecond
	default:
		fmt.Println("Unsupported frame-ms (use 10 or 20)")
		os.Exit(2)
	}
	if *opusPackPath != "" {
		raw, err := os.ReadFile(*opusPackPath)
		if err != nil {
			fmt.Println("Cannot read opuspack:", err)
			os.Exit(2)
		}
		tones = raw
	}
	if *clickMode && (*matrix || *adaptive || *srMode != "on" || *srInterval != 500 || *delay != 400) {
		fmt.Println("Use -clicks with default streaming settings only.")
		os.Exit(2)
	}
	if *clickDelays != "" && !*clickMode {
		fmt.Println("Use -click-delays with -clicks only.")
		os.Exit(2)
	}
	if (*srMode != "on" && *srMode != "off") || *srInterval < 20 || *srInterval > 30000 || (*srMode == "off" && *srInterval != 500) {
		fmt.Println("Invalid SR mode or interval")
		os.Exit(2)
	}
	ip := net.ParseIP(*target).To4()
	switch *delay {
	case 400, 200, 100, 60, 50, 40, 30, 20, 15, 10, 5, 0:
	default:
		fmt.Println("Unsupported delay")
		os.Exit(2)
	}
	var clickTargets []int
	if *clickMode && *clickDelays != "" {
		var err error
		clickTargets, err = parseClickDelays(*clickDelays)
		if err != nil {
			fmt.Println("Unsupported click delays")
			os.Exit(2)
		}
	}
	if *continuousRef {
		rounds := 2
		if len(clickTargets) > 0 {
			rounds = len(clickTargets)
		}
		if !*clickMode || runtime.GOOS == "windows" || rounds < 2 || rounds > 7 {
			fmt.Println("Invalid continuous reference option")
			os.Exit(2)
		}
	}
	if flag.NArg() != 0 || ip == nil || (!ip.IsPrivate() && !ip.IsLoopback()) || *port < 1 || *port > 65535 {
		flag.Usage()
		os.Exit(2)
	}
	if *report != "" {
		var err error
		logFile, err = os.OpenFile(*report, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			fmt.Println("Cannot create report. Use a new filename in a writable directory.")
			os.Exit(2)
		}
	}
	fmt.Println("Use low volume. This will interrupt playback. Only use your own receiver.")
	delays := []int{*delay}
	if *clickMode {
		delays = clickTargets
		if len(delays) == 0 {
			delays = []int{400, 100}
		}
		tones = clicks
		referenceSoftwareOnly = *root != ""
		if *continuousRef {
			continuousReference = true
			continuousReferenceRounds = len(delays)
		}
		evidence("clicks", "experimental=true absolute_latency=false ref_hz=%d cast_hz=2000 onset_analyzer=v2", referenceFreqHz)
	} else if *matrix {
		delays = []int{400, 200, 100, 60, 50, 40, 20, 100}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var err error
	for i, ms := range delays {
		if i > 0 {
			pause := time.Second
			if *clickMode {
				pause = 1700 * time.Millisecond
			}
			select {
			case <-time.After(pause):
			case <-ctx.Done():
			}
		}
		if ctx.Err() != nil {
			err = roundContextError(ctx)
			reportFailure(err)
			break
		}
		evidence("start", "run=%d delay_ms=%d adaptive=%t development_root=%t sr=%s sr_interval_ms=%d", i+1, ms, *adaptive, *root != "", *srMode, *srInterval)
		err = run(ctx, ip, *port, ms, *adaptive, *root)
		if err != nil {
			reportFailure(err)
			break
		}
		evidence("result", "ok protocol_only=true")
	}
	cleanupContinuousReference()
	if logFile != nil {
		logFile.Close()
		fmt.Println("Report:", *report)
	}
	if err != nil {
		os.Exit(1)
	}
}

func parseClickDelays(s string) ([]int, error) {
	var out []int
	for _, part := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		switch n {
		case 400, 200, 100, 60, 50, 40, 20:
		default:
			return nil, errors.New("unsupported delay")
		}
		out = append(out, n)
	}
	return out, nil
}

func reportFailure(err error) {
	evidence("result", "failed stage=%s", err)
	evidence("diagnostic", "%s", diagnosticFields(err))
}

func roundContextError(ctx context.Context) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		evidence("timeout", "total=30s")
		return newDiag("timeout", diagRoundTimeout)
	case errors.Is(ctx.Err(), context.Canceled):
		return newDiag("interrupted", diagUserInterrupt)
	}
	return newDiag("failed", diagReasonOther)
}

// closeOnCancel closes conn as soon as ctx is done so blocked reads and writes
// wake immediately. The returned stop function waits for the watcher to exit.
func closeOnCancel(ctx context.Context, closeFn func()) (stop func()) {
	done := make(chan struct{})
	stopCh := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			closeFn()
		case <-stopCh:
		}
	}()
	return func() {
		close(stopCh)
		<-done
	}
}

func run(ctx context.Context, ip net.IP, port, delay int, adaptive bool, root string) error {
	timeout := 30 * time.Second
	if *runDir != "" {
		timeout = 960 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: 8 * time.Second}
	raw, err := dialer.DialContext(ctx, "tcp4", (&net.TCPAddr{IP: ip, Port: port}).String())
	if err != nil {
		if ctx.Err() != nil {
			return roundContextError(ctx)
		}
		return diagDialError(err)
	}
	defer raw.Close()
	stopWatch := closeOnCancel(ctx, func() { _ = raw.Close() })
	defer stopWatch()

	// Cast authenticates the temporary TLS certificate with DeviceAuth before CONNECT.
	c := tls.Client(raw, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
	handshake, stopHandshake := context.WithTimeout(ctx, 8*time.Second)
	defer stopHandshake()
	if err := c.HandshakeContext(handshake); err != nil {
		if ctx.Err() != nil {
			return roundContextError(ctx)
		}
		return diagHandshakeError(err)
	}

	if err = authenticate(c, root); err != nil {
		if ctx.Err() != nil {
			return roundContextError(ctx)
		}
		return diagAuth(err)
	}
	evidence("auth", "verified=true")
	c.SetDeadline(time.Now().Add(10 * time.Second))
	var frames [][]byte
	for b := tones; len(b) > 0; {
		n := int(binary.LittleEndian.Uint16(b))
		frames = append(frames, b[2:n+2])
		b = b[2+n:]
	}
	if *frameLimit > 0 {
		if *frameLimit < len(frames) {
			frames = frames[:*frameLimit]
		} else if *frameLimit > len(frames) {
			orig := frames
			frames = make([][]byte, *frameLimit)
			for i := 0; i < *frameLimit; i++ {
				frames[i] = orig[i%len(orig)]
			}
		}
	}
	phase := "connect"
	err = session(ctx, c, ip, frames, delay, adaptive, &phase)
	if err != nil && ctx.Err() != nil {
		if ctx.Err() == context.DeadlineExceeded {
			evidence("timeout", "total=30s")
			d := newDiag("timeout", diagRoundTimeout)
			d.phase = phase
			return d.field("phase", phase)
		}
		return roundContextError(ctx)
	}
	return err
}
