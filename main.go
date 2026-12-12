package main

import (
	"bufio"
	"crypto/tls"
	_ "embed"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed pulse.opuspack
var tones []byte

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
	interactive := len(os.Args) == 1
	reader := bufio.NewReader(os.Stdin)
	target := flag.String("ip", "", "private IPv4 address of your Cast speaker")
	port := flag.Int("port", 8009, "Cast port")
	matrix := flag.Bool("matrix", false, "run 400, 200, 100, 60, 40, 20, 100 ms in separate sessions")
	delay := flag.Int("delay", 400, "target ms: 400, 200, 100, 60, 40 or 20")
	adaptive := flag.Bool("request-adaptive-ext", false, "request adaptive playout delay in the audio offer")
	root := flag.String("dev-root", "", "public test CA PEM for software receiver only")
	report := flag.String("evidence", "", "create a new sanitized report file")
	flag.Parse()
	if (*srMode != "on" && *srMode != "off") || *srInterval < 20 || *srInterval > 30000 || (*srMode == "off" && *srInterval != 500) {
		fmt.Println("Invalid SR mode or interval")
		os.Exit(2)
	}
	if interactive {
		fmt.Println("Home Max Probe | experimental")
		fmt.Println("Lower the speaker volume first. This interrupts playback and sends ten short tones.")
		fmt.Print("Speaker LAN IPv4 (blank to cancel): ")
		line, _ := reader.ReadString('\n')
		*target = strings.TrimSpace(line)
		if *target == "" {
			return
		}
		*report = "probe-" + time.Now().Format("20060102-150405") + ".evidence"
	}
	ip := net.ParseIP(*target).To4()
	switch *delay {
	case 400, 200, 100, 60, 40, 20:
	default:
		fmt.Println("Unsupported delay")
		os.Exit(2)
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
	if *matrix {
		delays = []int{400, 200, 100, 60, 40, 20, 100}
	}
	var err error
	for i, ms := range delays {
		if i > 0 {
			time.Sleep(time.Second)
		}
		evidence("start", "run=%d delay_ms=%d adaptive=%t development_root=%t sr=%s sr_interval_ms=%d", i+1, ms, *adaptive, *root != "", *srMode, *srInterval)
		err = run(ip, *port, ms, *adaptive, *root)
		if err != nil {
			evidence("result", "failed stage=%s", err)
			break
		}
		evidence("result", "ok protocol_only=true")
	}
	if logFile != nil {
		logFile.Close()
		fmt.Println("Report:", *report)
	}
	if interactive {
		fmt.Print("Press Enter to close.")
		reader.ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}
func run(ip net.IP, port, delay int, adaptive bool, root string) error {
	watchdog := time.AfterFunc(30*time.Second, func() { evidence("timeout", "total=30s"); os.Exit(1) })
	defer watchdog.Stop()
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 8 * time.Second}, "tcp4", (&net.TCPAddr{IP: ip, Port: port}).String(), &tls.Config{
		// Cast authenticates the temporary TLS certificate with DeviceAuth before CONNECT.
		InsecureSkipVerify: true, MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		return errors.New("tls")
	}
	defer c.Close()

	if err = authenticate(c, root); err != nil {
		return errors.New("device_auth")
	}
	evidence("auth", "verified=true")
	c.SetDeadline(time.Now().Add(10 * time.Second))
	var frames [][]byte
	for b := tones; len(b) > 0; {
		n := int(binary.LittleEndian.Uint16(b))
		frames = append(frames, b[2:n+2])
		b = b[2+n:]
	}
	return session(c, ip, frames, delay, adaptive)
}
