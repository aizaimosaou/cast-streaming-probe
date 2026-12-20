package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var origin = time.Now()

func now() float64           { return time.Since(origin).Seconds() }
func at(t float64) time.Time { return origin.Add(time.Duration(t * 1e9)) }
func check(e error) {
	if e != nil {
		panic(e)
	}
}

var out string
var logf *os.File

func log(s string, a ...any) {
	v := fmt.Sprintf(s, a...)
	fmt.Println(v)
	fmt.Fprintf(logf, "%.6f %s\n", now(), v)
}

type Ref struct {
	T       float64 `json:"t"`
	Present float64 `json:"present"`
	ID      int     `json:"id"`
}
type Part struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	Start    float64 `json:"start"`
	Cue      float64 `json:"cue"`
	Duration float64 `json:"duration"`
	Delay    int     `json:"delay"`
	Mode     string  `json:"ref_mode"`
	Refs     []Ref   `json:"refs"`
	Result   string  `json:"result"`
}

var parts []*Part

func save() {
	b, e := json.MarshalIndent(parts, "", "  ")
	check(e)
	check(os.WriteFile(out+"/timeline.json", b, 0600))
}

var helper *exec.Cmd
var input io.WriteCloser
var replies = make(chan string, 128)
var off int64
var serial int
var events = map[int]float64{}
var failed bool
var ctx context.Context

func until(kind string) string {
	timer := time.NewTimer(1600 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case line, ok := <-replies:
			if !ok {
				return ""
			}
			fmt.Fprintf(logf, "%.8f helper %s\n", now(), line)
			if strings.HasPrefix(line, kind) {
				return line
			}
			if strings.HasPrefix(line, "E ") {
				var id, valid int
				var cb, h, k int64
				if n, _ := fmt.Sscanf(line, "E %d %d %d %d %d", &id, &cb, &h, &k, &valid); n == 5 && valid == 1 {
					events[id] = float64(h+off)/1e9 + float64(k)/48000
				} else {
					failed = true
				}
			} else if strings.HasPrefix(line, "ERR") {
				failed = true
				return ""
			}
		case <-timer.C:
			return ""
		case <-ctx.Done():
			return ""
		}
	}
}
func syncClock() bool {
	best := int64(1 << 60)
	var value int64
	for i := 0; i < 20; i++ {
		a := time.Since(origin).Nanoseconds()
		fmt.Fprintln(input, "P")
		line := until("P ")
		b := time.Since(origin).Nanoseconds()
		var mach int64
		if _, e := fmt.Sscanf(line, "P %d", &mach); e != nil {
			return false
		}
		if b-a < best {
			best = b - a
			value = (a+b)/2 - mach
		}
	}
	log("clock offset_ns=%d min_rtt_ns=%d", value, best)
	if off == 0 {
		off = value
	} else {
		log("clock residual_ns=%d", value-off)
		if math.Abs(float64(value-off)) > 500000 {
			failed = true
		}
	}
	return true
}
func initHelper() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	d, e := exec.CommandContext(ctx, "/usr/bin/xcode-select", "-p").Output()
	if e != nil {
		return false
	}
	cl := strings.TrimSpace(string(d)) + "/usr/bin/clang"
	if _, e = os.Stat(cl); e != nil {
		cl = strings.TrimSpace(string(d)) + "/Toolchains/XcodeDefault.xctoolchain/usr/bin/clang"
	}
	if _, e = os.Stat(cl); e != nil {
		return false
	}
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tmp, e := os.MkdirTemp("", "hmref")
	if e != nil {
		return false
	}
	defer os.RemoveAll(tmp)
	cc := exec.CommandContext(c, cl, "-O2", "-std=c11", "ref.c", "-framework", "AudioToolbox", "-framework", "AudioUnit", "-framework", "CoreAudio", "-framework", "CoreFoundation", "-o", tmp+"/ref")
	cc.Stderr = logf
	if cc.Run() != nil {
		return false
	}
	helper = exec.CommandContext(ctx, tmp+"/ref")
	helper.Stderr = logf
	input, e = helper.StdinPipe()
	if e != nil {
		return false
	}
	r, e := helper.StdoutPipe()
	if e != nil {
		return false
	}
	if helper.Start() != nil {
		return false
	}
	go func() {
		defer close(replies)
		s := bufio.NewScanner(r)
		for s.Scan() {
			replies <- s.Text()
		}
	}()
	return until("READY") != "" && syncClock()
}

type tone struct {
	id       int
	t        float64
	freq, ms int
}

func pulse(t float64, h, ms int) tone { serial++; return tone{serial, t, h, ms} }
func sendTones(ts []tone) bool {
	for _, a := range ts {
		fmt.Fprintf(input, "A %d %d %d %d\n", a.id, int64(a.t*1e9)-off, a.freq, a.ms)
		if until("OK") == "" {
			return false
		}
	}
	return true
}
func wav(ts []tone, base float64, file string) {
	last := ts[len(ts)-1]
	size := int((last.t-base+.3)*48000) * 2
	f, e := os.Create(file)
	check(e)
	defer f.Close()
	f.WriteString("RIFF")
	binary.Write(f, binary.LittleEndian, uint32(size+36))
	f.WriteString("WAVEfmt ")
	binary.Write(f, binary.LittleEndian, []uint32{16, 65537, 48000, 96000, 1048578})
	f.WriteString("data")
	binary.Write(f, binary.LittleEndian, uint32(size))
	check(f.Truncate(int64(size + 44)))
	for _, a := range ts {
		n := 48 * a.ms
		s := make([]int16, n)
		for i := range s {
			x := math.Pi * float64(i)
			s[i] = int16(5900 * math.Pow(math.Sin(x/float64(n)), 2) * math.Sin(2*x*float64(a.freq)/48000))
		}
		_, e = f.Seek(44+int64(math.Round((a.t-base)*48000))*2, 0)
		check(e)
		check(binary.Write(f, binary.LittleEndian, s))
	}
}

var native bool
var lab bool
var ips []string
var active *exec.Cmd
var stopAt float64

func playback(ts []tone, base float64) string {
	if lab {
		return "simulation"
	}
	if native && sendTones(ts) {
		return "coreaudio"
	}
	if native {
		failed = true
		native = false
		helper.Process.Kill()
		log("helper failed; relative only")
	}
	file := out + "/reference.wav"
	wav(ts, base, file)
	time.Sleep(time.Until(at(base)))
	active = exec.CommandContext(ctx, "/usr/bin/afplay", file)
	active.Stderr = logf
	if active.Start() != nil {
		active = nil
		return "missing"
	}
	return "afplay"
}
func endPlayback() {
	if active != nil {
		active.Process.Kill()
		active.Wait()
		active = nil
		os.Remove(out + "/reference.wav")
	}
}

func stage(name, kind string, delay int, secs float64, stop bool) bool {
	if ctx.Err() != nil {
		return false
	}
	log("Running %s %d ms / %.1f s", name, delay, secs)
	sub, kill := context.WithTimeout(ctx, time.Duration((secs+20)*1e9))
	defer kill()
	dirs := []string{name}
	assets := []string{kind}
	frame := "20"
	if kind == "dual" {
		dirs = []string{name + "L", name + "R"}
		assets = []string{"left", "right"}
	}
	if kind == "quick" {
		assets = []string{"pulse_10ms_lowdelay"}
		frame = "10"
	}
	ended := make(chan error, 2)
	for i, d := range dirs {
		dir := out + "/" + d
		check(os.Mkdir(dir, 0700))
		args := []string{"-ip", ips[i], "-delay", strconv.Itoa(delay), "-frame-ms", frame, "-opuspack", "assets/" + assets[i] + ".opuspack", "-evidence", dir + "/evidence", "-p20-dir", dir, "-p20-limit", strconv.Itoa(int(math.Round(secs*1000)) / mustInt(frame))}
		if stop {
			args = append(args, "-p20-stop")
		}
		if lab {
			args = append(args, "-port", strconv.Itoa(18421+i), "-dev-root", "gate/rx"+strconv.Itoa(i)+"/generated_root_cast_receiver.crt")
		}
		c := exec.CommandContext(sub, "./probe", args...)
		f, e := os.Create(dir + "/console")
		check(e)
		c.Stdout = f
		c.Stderr = f
		check(c.Start())
		f.Close()
		go func() { ended <- c.Wait() }()
	}
	untilReady := now() + 11
	for _, d := range dirs {
		for {
			if _, e := os.Stat(out + "/" + d + "/ready"); e == nil {
				break
			}
			select {
			case e := <-ended:
				log("%s setup failed %v", d, e)
				return false
			case <-sub.Done():
				return false
			case <-time.After(time.Millisecond * 10):
			}
			if now() > untilReady {
				log("timeout %s ready", d)
				return false
			}
		}
	}
	start := now() + 1.4

	if name == "long20" {
		stopAt = start + secs
	}
	part := &Part{name, kind, start, start - 1.1, secs, delay, "none", []Ref{}, "pending"}
	if kind != "quick" {
		ts := []tone{}
		for i := 0; i < 3; i++ {
			ts = append(ts, pulse(part.Cue+float64(i)*.25, 900, 50))
		}
		if kind != "dual" {
			for _, w := range []int{0, 300, 600, 885} {
				for j := 2; j <= 6; j++ {
					t := float64(w + j)
					if t+.1 >= secs {
						continue
					}
					a := pulse(start+t-.15, 1300, 10)
					ts = append(ts, a)
					part.Refs = append(part.Refs, Ref{t, a.t, a.id})
				}
			}
		}
		part.Mode = playback(ts, part.Cue-.08)
		parts = append(parts, part)
		save()
	}
	defer endPlayback()
	sample := time.Now()
	planned := sample.UnixNano() + at(start).Sub(sample).Nanoseconds()
	log("%s start_unix_ns=%d start_rel=%.9f", name, planned, start)
	for _, d := range dirs {
		path := out + "/" + d + "/start"
		check(os.WriteFile(path+".tmp", []byte(strconv.FormatInt(planned, 10)), 0600))
		check(os.Rename(path+".tmp", path))
	}
	ok := true
	for range dirs {
		if e := <-ended; e != nil {
			log("%s failed %v", name, e)
			ok = false
			kill()
		}
	}
	if native {
		fmt.Fprintln(input, "P")
		if until("P ") == "" {
			failed = true
		}
		if !ok && kind != "quick" {
			fmt.Fprintln(input, "X")
			if until("OK") == "" {
				failed = true
			}
		}
		for j, r := range part.Refs {
			if t, found := events[r.ID]; found {
				part.Refs[j].Present = t
			} else if ok || start+r.T < now()-.1 {
				part.Mode = "missing"
			}
		}
	}
	if !ok {
		part.Duration = math.Max(0, math.Min(now()-start, secs))
		part.Result = "failed"
		for len(part.Refs) > 0 && part.Refs[len(part.Refs)-1].T+.1 >= part.Duration {
			part.Refs = part.Refs[:len(part.Refs)-1]
		}
	} else {
		part.Result = "completed"
	}
	save()
	if kind == "quick" {
		b, _ := os.ReadFile(out + "/" + name + "/evidence")
		s := string(b)
		if ok && strings.Contains(s, "event_decode_unique_frames=1200") && strings.Contains(s, "event_play_unique_frames=1200") {
			log("10ms decode+play confirmed")
		} else {
			log("10ms decode+play unconfirmed; continuing at 20ms frames")
		}
	}
	return ok
}
func mustInt(s string) int { n, e := strconv.Atoi(s); check(e); return n }
func main() {
	var cancel context.CancelFunc
	interrupt, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel = context.WithDeadline(interrupt, at(1185))
	defer cancel()
	args := os.Args[1:]
	lab = runtime.GOOS == "linux" && len(args) > 0 && args[0] == "--lab"
	if lab {
		ips = []string{"127.0.0.1", "127.0.0.1"}
	} else {
		if len(args) < 1 || len(args) > 2 {
			fmt.Println("用法：./run 左箱IPv4 [右箱IPv4]")
			os.Exit(2)
		}
		for _, a := range args {
			ip := net.ParseIP(a)
			if ip == nil || ip.To4() == nil || !ip.IsPrivate() {
				panic("请填写音箱的局域网 IPv4 地址")
			}
		}
		if len(args) == 2 && args[0] == args[1] {
			panic("双机地址不能相同")
		}
		ips = args
	}
	out = "p20-" + time.Now().Format("20060102-150405")
	check(os.Mkdir(out, 0700))
	var e error
	logf, e = os.Create(out + "/session.log")
	check(e)
	log("保持低音量，测试会中断当前播放。只使用自己的音箱。")
	native = initHelper()
	if !native {
		if helper != nil && helper.Process != nil {
			helper.Process.Kill()
			helper.Wait()
		}
		log("未启用原生参考，声学结果仅作相对比较。")
	}
	stage("quick", "quick", 40, 12, false)
	if !lab {
		fmt.Println("请固定手机，放在左右箱中垂线上，尽量与 Mac 等距，开勿扰并开始录音，按回车。请避开私人谈话。")
		ready := make(chan bool, 1)
		go func() { _, e := bufio.NewReader(os.Stdin).ReadString('\n'); ready <- e == nil }()
		select {
		case ok := <-ready:
			if !ok {
				return
			}
		case <-time.After(90 * time.Second):
			fmt.Println("等待超时，未启动声学测量")
			return
		case <-ctx.Done():
			return
		}
	}
	for i, d := range []int{20, 40, 20} {
		stage(fmt.Sprintf("s%d", i+1), "single", d, 8, false)
	}
	if len(ips) == 2 {
		if now() < 198 {
			stage("d1", "dual", 40, 7, false)
		}
		if now() < 218 {
			stage("d2", "dual", 40, 7, false)
		}
		if now() < 249 {
			stage("d3", "dual", 40, 24, false)
		}
	}
	budget := math.Min(900, 1164-now())
	if lab && len(args) > 1 {
		budget = float64(mustInt(args[1]))
	}
	stopAt = now() + budget
	if budget > 9 && !stage("long20", "long", 20, math.Floor(budget), true) {
		remaining := math.Floor(stopAt - now() - 13)
		if remaining >= 8 {
			stage("long40", "long", 40, remaining, false)
		}
	}
	if native && !syncClock() {
		failed = true
	}
	if failed {
		for _, p := range parts {
			if p.Mode == "coreaudio" {
				p.Mode = "clock_uncertain"
			}
		}
		save()
	}
	base := now() + .3
	playback([]tone{pulse(base, 900, 50), pulse(base+.25, 900, 50)}, base-.08)
	time.Sleep(time.Until(at(base + .7)))
	endPlayback()
	if native {
		fmt.Fprintln(input, "Q")
		input.Close()
		helper.Wait()
	}
	log("结束，请停止手机录音。Mac 内置扬声器额外延迟 UNKNOWN。")
	check(logf.Close())
	bundle := "p20-bundle.tar.gz"
	if _, err := os.Stat(bundle); err == nil {
		bundle = out + "-bundle.tar.gz"
	}
	check(exec.Command("/usr/bin/tar", "-czf", bundle, "-C", out, ".").Run())
	fmt.Println("请分别回传 " + bundle + " 和手机原始 M4A。若方便，附手机到 Mac 和各音箱的大致距离。")
}
