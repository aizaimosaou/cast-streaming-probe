package main

import (
	"bufio"
	"context"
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
	Control   string  `json:"control"`
	Dose      int     `json:"dose_frames"`
	SR        int     `json:"sr_offset_ms"`
	Wait      int     `json:"wait_ms"`
	Ready     float64 `json:"ready_observed"`
	Early     int     `json:"early_ms"`
	DropAt    int     `json:"drop_at"`
	DropCount int     `json:"drop_count"`
	DropGap   bool    `json:"drop_gap_rtp"`
	Stalls    string  `json:"stalls"`
	FrameMS   int     `json:"frame_ms"`
	Side      int     `json:"side"`
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	Start     float64 `json:"start"`
	Cue       float64 `json:"cue"`
	Duration  float64 `json:"duration"`
	Delay     int     `json:"delay"`
	Mode      string  `json:"ref_mode"`
	Refs      []Ref   `json:"refs"`
	Result    string  `json:"result"`
}

var parts []*Part

func save() {
	b, e := json.MarshalIndent(parts, "", "  ")
	check(e)
	check(os.WriteFile(out+"/timeline.json", b, 0600))
}

var helper *exec.Cmd
var input io.WriteCloser
var replies = make(chan string, 512)
var off int64
var serial int
var events = map[int]float64{}
var failed bool
var ctx context.Context

func until(kind string) string {
	timer := time.NewTimer(5 * time.Second)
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
	log("检查开发工具与 macOS SDK…")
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
	sdk, e := exec.CommandContext(c, "/usr/bin/xcrun", "--sdk", "macosx", "--show-sdk-path").Output()
	if e != nil || strings.TrimSpace(string(sdk)) == "" {
		return false
	}
	cc := exec.CommandContext(c, cl, "-isysroot", strings.TrimSpace(string(sdk)), "-O2", "-std=c11", "ref.c", "-framework", "AudioToolbox", "-framework", "AudioUnit", "-framework", "CoreAudio", "-framework", "CoreFoundation", "-o", tmp+"/ref")
	cc.Stderr = logf
	log("编译原生参考，最多 30 秒…")
	if err := cc.Run(); err != nil {
		log("参考编译失败 %v", err)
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

var native bool
var lab bool
var ips []string

func playback(ts []tone) string {
	if lab {
		return "simulation"
	}
	if !sendTones(ts) {
		failed = true
		return "missing"
	}
	return "coreaudio"
}

func stage(name, kind string, delay int, secs float64, side, early, sr, wait int, stalls, mode string, dose int) bool {
	if ctx.Err() != nil {
		return false
	}
	log("Running %s target=%d ms early=%d ms / %.1f s", name, delay, early, secs)
	sub, kill := context.WithTimeout(ctx, time.Duration((secs+20)*1e9))
	defer kill()
	dirs := []string{name}
	assets := []string{kind}
	frame := "20"
	if kind == "dual" {
		dirs = []string{name + "L", name + "R"}
		assets = []string{"left", "right"}
	}
	if kind == "single10" || kind == "digital" || kind == "bed" || kind == "active" || kind == "squeeze" {
		frame = "10"
	}
	ended := make(chan error, 2)
	for i, d := range dirs {
		dir := out + "/" + d
		check(os.Mkdir(dir, 0700))
		args := []string{"-ip", ips[side+i], "-delay", strconv.Itoa(delay), "-frame-ms", frame, "-opuspack", "assets/" + assets[i] + ".opuspack", "-evidence", dir + "/evidence", "-p20-dir", dir, "-p20-limit", strconv.Itoa(int(math.Round(secs*1000)) / mustInt(frame))}
		if kind=="squeeze" {
   args[len(args)-1]=strconv.Itoa(int(secs*100)-1)
   args=append(args,"-mapping",strings.Split(name,"_")[0])
  }
  if strings.HasPrefix(name,"delayed_"){args=append(args,"-delayed-sr")}
  args = append(args, "-sr-offset-ms", strconv.Itoa(sr), "-early", strconv.Itoa(early), "-stalls", stalls, "-p26", mode, "-dose", strconv.Itoa(dose))
		if lab {
			args = append(args, "-port", strconv.Itoa(18421+side+i), "-dev-root", "gate/rx"+strconv.Itoa(side+i)+"/generated_root_cast_receiver.crt")
		}
		c := exec.CommandContext(sub, "./probe", args...)
		f, e := os.Create(dir + "/console")
		check(e)
		c.Stdout = f
		c.Stderr = f
		err := c.Start()
		f.Close()
		if err != nil {
			log("%s 启动 probe 失败 %v", d, err)
			return false
		}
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
	readyAt := now()
	start := readyAt + float64(wait)/1000
	part := &Part{mode, dose, sr, wait, readyAt, early, -1, 0, mode != "observe", stalls, mustInt(frame), side, name, kind, start, start - 1.1, secs, delay, "none", []Ref{}, "pending"}
	{
		ts := []tone{}
		for i := 0; i < 3; i++ {
			ts = append(ts, pulse(part.Cue+float64(i)*.25, 900, 50))
		}
		if kind == "digital" || kind == "bed" || kind == "active" || kind == "squeeze" {
			for w := 0; float64(w) < secs; w += 32 {
				for j := 3; j <= 62; j++ {
					t := float64(w) + float64(j)/2
					if t+.1 >= secs {
						continue
					}
					a := pulse(start+t-.15, 1300, 10)
					ts = append(ts, a)
					part.Refs = append(part.Refs, Ref{t, a.t, a.id})
				}
			}
		} else if kind != "dual" {
			for w := 0; float64(w) < secs; w += 8 {
				if secs > 32 && w%32 != 0 && w != 168 && w != 176 && w != 184 {
					continue
				}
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
		part.Mode = playback(ts)
		parts = append(parts, part)
		save()
	}
	if failed {
		return false
	}
	sample := time.Now()
	planned := sample.UnixNano() + at(start).Sub(sample).Nanoseconds() - int64(early)*1000000
	log("%s start_unix_ns=%d start_rel=%.9f", name, planned, start)
	for _, d := range dirs {
		path := out + "/" + d + "/start"
		check(os.WriteFile(path+".tmp", []byte(strconv.FormatInt(planned, 10)), 0600))
		check(os.Rename(path+".tmp", path))
	}
	ok := true
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for left := len(dirs); left > 0; {
		select {
		case <-ticker.C:
			info, err := os.Stat(out + "/" + dirs[0] + "/send.csv")
			if err == nil {
				log("%s 进度 %.0f / %.0f 秒，发送日志 %d B", name, math.Max(0, now()-start), secs, info.Size())
			}
		case e := <-ended:
			left--
			if e != nil {
				log("%s failed %v", name, e)
				ok = false
				kill()
			}
		}
	}
	if native {
		fmt.Fprintln(input, "P")
		if until("P ") == "" {
			failed = true
		}
		if !ok {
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
	return ok
}
func mustInt(s string) int { n, e := strconv.Atoi(s); check(e); return n }
func auxiliary() func() {
	// The optional microphone outputs tone levels only.
	c, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	tmp, e := os.MkdirTemp("", "p26mic")
	if e != nil {
		log("麦克风临时目录不可用 %v", e)
		return nil
	}
	defer os.RemoveAll(tmp)
	cc := exec.CommandContext(c, "/usr/bin/xcrun", "--sdk", "macosx", "swiftc", "-parse-as-library", "-swift-version", "5", "-O", "mic.swift", "-Xlinker", "-sectcreate", "-Xlinker", "__TEXT", "-Xlinker", "__info_plist", "-Xlinker", "mic.plist", "-o", tmp+"/mic")
	cc.Stderr = logf
	if cc.Run() != nil {
		return nil
	}
	proc := exec.CommandContext(ctx, tmp+"/mic", out+"/mic.csv")
	proc.Stderr = logf
	stdin, e := proc.StdinPipe()
	if e != nil {
		return nil
	}
	stdout, e := proc.StdoutPipe()
	if e != nil || proc.Start() != nil {
		return nil
	}
	line := make(chan string, 1)
	go func() { b := bufio.NewReader(stdout); s, _ := b.ReadString('\n'); line <- s; io.Copy(io.Discard, b) }()
	select {
	case s := <-line:
		if strings.HasPrefix(s, "READY") {
			log("mic %s", strings.TrimSpace(s))
			return func() {
				fmt.Fprintln(stdin, "Q")
				stdin.Close()
				if e := proc.Wait(); e != nil {
					log("麦克风记录不完整 %v", e)
				}
			}
		}
	case <-c.Done():
	}
	proc.Process.Kill()
	proc.Wait()
	return nil
}
func watchNetwork(c context.Context, ip string, path string, done chan<- bool) {
	defer func() { done <- true }()
	f, e := os.Create(path)
	if e != nil {
		return
	}
	defer f.Close()
	p := exec.CommandContext(c, "/sbin/ping", "-n", "-i", "1", ip)
	p.Stderr = f
	pipe, e := p.StdoutPipe()
	if e != nil || p.Start() != nil {
		fmt.Fprintln(f, "ping unavailable")
		return
	}
	sc := bufio.NewScanner(pipe)
	for sc.Scan() {
		fmt.Fprintf(f, "%.6f %s\n", now(), sc.Text())
	}
	p.Wait()
}

func preflight() bool {
	log("预检约半分钟，先不要录音。请听 Mac 和音箱是否出声。")
	type trial struct {
		name, kind           string
		delay, seconds, side int
	}
	checks := []trial{{"check_L10", "single10", 40, 8, 0}, {"check_20", "single10", 20, 8, 0}}
	for _, q := range checks {
		if !stage(q.name, q.kind, q.delay, float64(q.seconds), q.side, 0, 0, 1400, "", "observe", 0) || failed {
			return false
		}
		part := parts[len(parts)-1]
		if !lab && (part.Mode != "coreaudio" || !syncClock() || failed) {
			log("%s 缺少有效参考事件或时钟不稳", q.name)
			return false
		}
		dirs := []string{q.name}
		if q.kind == "dual" {
			dirs = []string{q.name + "L", q.name + "R"}
		}
		for _, dir := range dirs {
			data, err := os.ReadFile(out + "/" + dir + "/evidence")
			if err != nil {
				log("%s 证据读取失败 %v", dir, err)
				return false
			}
			if !lab {
				raw, readErr := os.ReadFile(out + "/" + dir + "/send.csv")
				lines := strings.Split(string(raw), "\n")
				var stamp int64
				if readErr != nil || len(lines) < 2 {
					log("缺少发送时间戳，停止预检")
					return false
				}
				fields := strings.Split(lines[1], ",")
				if len(fields) != 4 {
					return false
				}
				stamp, readErr = strconv.ParseInt(fields[3], 10, 64)
				residual := float64(stamp+off)/1e6 - part.Start*1000
				log("%s 首帧发送相对原生时钟计划 %.3f ms", dir, residual)
				if readErr != nil || residual < -2 || residual > 100 {
					log("发送时钟与原生参考不一致，停止预检")
					return false
				}
			}
			played, late := -1, -1
			for _, word := range strings.Fields(string(data)) {
				fmt.Sscanf(word, "event_play_unique_frames=%d", &played)
				fmt.Sscanf(word, "event_play_delay_positive_frames=%d", &late)
			}
			expected := q.seconds * 1000 / part.FrameMS
			log("%s 播放回报 %d/%d，正迟到 %d", dir, played, expected, late)
			if played <= 0 || !strings.Contains(string(data), "result ok") {
				log("%s 没有有效播放回报", dir)
				return false
			}
			if played < expected || late > 0 {
				log("存在迟到或反馈缺报，保留本次记录。")
			}
		}
	}
	check(os.Rename(out+"/timeline.json", out+"/preflight.json"))
	parts = nil
	return true
}
func main() {
	var cancel context.CancelFunc
	interrupt, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel = context.WithDeadline(interrupt, at(2100))
	defer cancel()
	args := os.Args[1:]
	mic := len(args) > 0 && args[0] == "--mic"
	if mic {
		args = args[1:]
	}
	lab = runtime.GOOS == "linux" && len(args) > 0 && args[0] == "--lab"
	if lab {
		ips = []string{"127.0.0.1"}
	} else {
		if len(args) != 1 {
			fmt.Println("用法：./run [--mic] 音箱IPv4")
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
	out = "p27-" + time.Now().Format("20060102-150405")
	check(os.Mkdir(out, 0700))
	var e error
	logf, e = os.Create(out + "/session.log")
	check(e)
	log("保持低音量，测试会中断当前播放。只使用自己的音箱。")
	if !lab {
		for _, ip := range ips {
			begin := now()
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, "8009"), 3*time.Second)
			if err != nil {
				log("音箱 %s 的 Cast 端口不可达，请检查 IP 和局域网。", ip)
				os.Exit(1)
			}
			log("Cast TCP connect %.3f ms", (now()-begin)*1000)
			conn.Close()
		}
	}
	var finishMic func()
	if mic && !lab {
		log("编译麦克风助手并请求授权，最多 60 秒。仅保存五个频率的强度和时间。")
		finishMic = auxiliary()
		if finishMic == nil {
			log("麦克风辅助不可用，仍要求原生输出和手机录音。")
		}
	}
	native = initHelper()
	if native && !lab {
		a := pulse(now()+.35, 1300, 10)
		native = sendTones([]tone{a})
		time.Sleep(time.Until(at(a.t + .3)))
		if native {
			fmt.Fprintln(input, "P")
			native = until("P ") != "" && events[a.id] > 0 && !failed
		}
		if native {
			log("原生参考输出时间戳通过，事件偏差 %.3f ms", (events[a.id]-a.t)*1000)
		}
	}
	if !native && !lab {
		if helper != nil && helper.Process != nil {
			helper.Process.Kill()
			helper.Wait()
		}
		if finishMic != nil {
			finishMic()
		}
		log("原生参考未就绪，已停止。请回传 %s/session.log，无需录音。", out)
		os.Exit(1)
	}

	if !preflight() {
		log("预检未通过，请勿录音。保留窗口并回传诊断包。")
		cancel()
		os.Exit(1)
	}
	if finishMic != nil {
		if f, err := os.Stat(out + "/mic.csv"); err != nil || f.Size() < 1024 {
			log("警告：麦克风辅助没有足够数据。以手机录音为准。")
		} else {
			log("麦克风辅助文件已有数据，仍需手机录音。")
		}
	}
	log("预检通过。")
	if lab && len(args) > 1 && args[1] == "check" {
		return
	}
	if !lab {
		fmt.Println("确认 Mac 和所测音箱均出声，若无声按 Ctrl+C。")
		fmt.Println("请在 3 分钟内操作。请固定手机，尽量与 Mac 和音箱等距，开启勿扰并开始录音，按回车。约 17–19 分钟，保持开盖，避开私人谈话。")
		ready := make(chan bool, 1)
		go func() { _, e := bufio.NewReader(os.Stdin).ReadString('\n'); ready <- e == nil }()
		select {
		case ok := <-ready:
			if !ok {
				os.Exit(1)
			}
		case <-time.After(180 * time.Second):
			fmt.Println("等待超时，未启动声学测量")
			os.Exit(1)
		case <-ctx.Done():
			os.Exit(1)
		}
	}
	netCtx, netCancel := context.WithCancel(ctx)
	done := make(chan bool, len(ips)+1)
 monitors:=len(ips)
	if !lab {
		route,err:=exec.Command("/sbin/route","-n","get","default").Output()
  gateway:=""
  if err==nil {for _,line:=range strings.Split(string(route),"\n"){f:=strings.Fields(line);if len(f)==2 && f[0]=="gateway:" && net.ParseIP(f[1])!=nil {gateway=f[1]}}}
  if gateway!="" {monitors++;go watchNetwork(netCtx,gateway,out+"/gateway.log",done)} else {log("gateway unavailable")}
  for i, ip := range ips {
			go watchNetwork(netCtx, ip, fmt.Sprintf("%s/network%d.log", out, i), done)
		}
	}
	incomplete := false
	run := func(name, kind string, d, early, sr, secs, wait int, stalls, mode string, dose int) {
		if failed || ctx.Err() != nil {
			incomplete = true
			return
		}
		if !stage(name, kind, d, float64(secs), 0, early, sr, wait, stalls, mode, dose) {
			incomplete = true
			return
		}
		if mode == "dose" {
			data, e := os.ReadFile(out + "/" + name + "/control.csv")
			if e != nil || strings.Count(string(data), "skip,") != dose {
				incomplete = true
				log("%s 恢复量未达计划", name)
			}
		}
		if !lab && (parts[len(parts)-1].Mode != "coreaudio" || !syncClock()) {
			failed = true
		}
	}
	log("P27 RTP comparison")
 for i,m:=range []string{"active","continuous","mapped","jump","jump","mapped","continuous","active"}{
  kind:="squeeze"
  if m=="active"{kind="active"}
  run(fmt.Sprintf("%s_%d",m,i),kind,15,30,0,20,1400,"425:54","observe",0)
 }
 run("jump_tone","squeeze",15,30,0,20,1400,"","observe",0)
 for _,e:=range []int{10,30}{
  for _,d:=range []int{0,1}{
   mode:="observe";if d>0{mode="dose"}
   run(fmt.Sprintf("depth%d_d%d",e,d),"digital",15,e,0,18,1400,"",mode,d)
  }
 }
 for i,m:=range []string{"baseline","delayed","fixed","fixed","delayed","baseline"}{
  sr:=20;if m=="baseline"{sr=0}
  run(fmt.Sprintf("%s_%d",m,i),"active",20,0,sr,52,1400,"","observe",0)
 }
 for i,m:=range []string{"baseline","delayed","fixed","delayed"}{
  sr:=20;if m=="baseline"{sr=0}
  run(fmt.Sprintf("%s_e30_%d",m,i),"active",20,30,sr,52,1400,"","observe",0)
 }
 run("period","active",15,30,0,130,1400,"","observe",0)
 netCancel()
	if !lab {
		for i:=0;i<monitors;i++ {
			<-done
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
	playback([]tone{pulse(base, 900, 50), pulse(base+.25, 900, 50)})
	time.Sleep(time.Until(at(base + .7)))

	if native {
		fmt.Fprintln(input, "Q")
		input.Close()
		helper.Wait()
	}
	if finishMic != nil {
		finishMic()
	}
	log("结束，请停止手机录音。正在打包，请等候文件名显示。")
	check(logf.Close())
	bundle := "p27-bundle.tar.gz"
	if _, err := os.Stat(bundle); err == nil {
		bundle = out + "-bundle.tar.gz"
	}
	check(exec.Command("/usr/bin/tar", "-czf", bundle, "-C", out, ".").Run())
	if failed {
		fmt.Println("本次参考无效，请回传", bundle)
		os.Exit(1)
	}
	if incomplete {
		fmt.Println("有阶段未完成，请回传", bundle, "和手机原始录音。")
		os.Exit(1)
	}
	fmt.Println("请分别回传 " + bundle + " 和手机原始 M4A。若方便，附手机到 Mac 和各音箱的大致距离。")
}
