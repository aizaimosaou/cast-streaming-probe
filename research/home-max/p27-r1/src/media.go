package main

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "unsafe"
)

//go:linkname monotonicNS runtime.nanotime
func monotonicNS() int64

const (
	mediaPayloadType = 96
	mediaMarkerBit   = 0x80

	mediaDrainTimeout   = 10 * time.Second
	mediaDiagInterval   = 200 * time.Millisecond
	mediaDiagLateLimit  = 5 * time.Millisecond
	mediaMinRTT         = 75 * time.Microsecond
	mediaNTPUnixOffset  = 2208988800
	mediaRTPHeaderSize  = 19
	mediaAllPacketsLost = 0xffff
)

var (
	mediaRTPStep       int64 = 960
	mediaFrameInterval       = 20 * time.Millisecond
)

var (
	mediaErrInvalid     = errors.New("media: invalid argument")
	mediaErrWrite       = errors.New("media: write failed")
	mediaErrRead        = errors.New("media: read failed")
	mediaErrDrain       = errors.New("media: drain timeout")
	mediaErrLateWindows = errors.New("media: consecutive late windows")
	mediaErrAckGap      = errors.New("media: acknowledgement gap limit")
)

type mediaCheckpointJump struct {
	frame     int64
	elapsedMS int64
	from      int64
	to        int64
}

var early = flag.Int("early", 0, "initial silence lead in ms")
var gap = flag.Bool("gap", false, "restore real timeline at frame 100")
var stallsFlag = flag.String("stalls", "", "comma-separated frame:ms stalls, e.g. 400:30,800:50")
var dropAt = flag.Int("drop-at", -1, "silence drop recovery start frame (wire frame index)")
var dropCount = flag.Int("drop-count", 0, "number of 10ms silence frames to drop without sending")
var dropGapRTP = flag.Bool("drop-gap-rtp", false, "advance RTP timestamp across dropped silence frames")
var srOffsetMS = flag.Int("sr-offset-ms", 0, "Sender Report RTP timestamp offset in milliseconds (0, 10, 20 or 40)")

func wireTime(i int) int64 {
	if *mapping=="mapped" || (*mapping=="jump" && i>=619) {return consumed(i)}
 t := int64(i) * mediaRTPStep
	if *gap && i >= 100 {
		t += int64(*early) * 48
	}
	if *dropGapRTP && *dropAt >= 0 && *dropCount > 0 && i >= *dropAt {
		t += int64(*dropCount) * mediaRTPStep
	}
	return t
}

func wireFrame(timestamp uint32) (int64, bool) {
	if mediaRTPStep <= 0 {
		return 0, false
	}
	var gapOff, dropOff int64
	if *gap {
		gapOff = int64(*early) * 48
	}
	if *dropGapRTP && *dropAt >= 0 && *dropCount > 0 {
		dropOff = int64(*dropCount) * mediaRTPStep
	}
	ts := int64(timestamp)
	for _, off := range [...]int64{0, gapOff, dropOff, gapOff + dropOff} {
		rem := ts - off
		if rem < 0 || rem%mediaRTPStep != 0 {
			continue
		}
		frame := rem / mediaRTPStep
		if wireTime(int(frame)) == ts {
			return frame, true
		}
	}
	return 0, false
}

var runDir = flag.String("p20-dir", "", "session record directory")
var stopEarly = flag.Bool("p20-stop", false, "stop failed stream")
var frameLimit = flag.Int("p20-limit", 0, "maximum frames")

type mediaState struct {
	ctrl                 *control26
	events               *bufio.Writer
	late                 map[int64]int
	mu                   sync.Mutex
	lastEnqueued         int64
	checkpoint           int64
	haveCheckpoint       bool
	checkpointCount      int
	delayFirst           int
	delayLast            int
	delayMin             int
	delayMax             int
	start                time.Time
	firstCheckpointMS    int64
	haveFirstCheckpoint  bool
	lastCheckpointAt     time.Time
	maxCheckpointGapMS   int64
	checkpointJumps      int
	checkpointJumpsFirst []mediaCheckpointJump
	acked                map[int64]bool
	lastSent             []time.Time
	resend               []int64
	resendPending        map[int64]bool
	srTimes              map[uint32]time.Time
	rtt                  time.Duration
	rawRTT               time.Duration
	rttSamples           int
	eventFrames          map[int64]bool
	eventSeen            [4]map[int64]bool
	playDelays           []int
	playDuplicates       int
	playPositive         int
	readErr              error
}

type mediaStreamer struct {
	conn        *net.UDPConn
	ssrc        uint32
	seq         uint16
	start       time.Time
	encrypted   [][]byte
	sr          *bufio.Writer
	state       *mediaState
	packetsSent int64
	octetsSent  int64
	retransmits int64
}

var mapping = flag.String("mapping", "", "continuous, mapped or jump")
var delayedSR = flag.Bool("delayed-sr", false, "start the SR offset after ten seconds")

func consumed(i int) int64 {
 if *mapping == "" || i <= 520 {return int64(i)*480}
 if i >= 619 {return int64(i+1)*480}
 return 249600 + int64(((i-520)*48000+98)/99)
}

func stream(conn *net.UDPConn, ssrc, receiverSSRC uint32, key, iv []byte, frames [][]byte, delay int) (retErr error) {
	if *mapping != "" && (*mode26!="observe" || len(frames)<600 || (*mapping!="continuous" && *mapping!="mapped" && *mapping!="jump")) {return mediaErrInvalid}
 if *delayedSR && (*srOffsetMS!=20 || *mode26!="observe" || *mapping!="") {return mediaErrInvalid}
 if *mode26 != "" && *runDir == "" {
		return mediaErrInvalid
	}
	if *srOffsetMS != 0 && *srOffsetMS != 10 && *srOffsetMS != 20 && *srOffsetMS != 40 {
		return mediaErrInvalid
	}
	if conn == nil || len(key) != aes.BlockSize || len(iv) != aes.BlockSize || len(frames) == 0 {
		return mediaErrInvalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return mediaErrInvalid
	}

	encrypted := make([][]byte, 256)
	st := &mediaState{
		lastEnqueued:       -1,
		checkpoint:         -1,
		delayFirst:         -1,
		delayLast:          -1,
		delayMin:           -1,
		delayMax:           -1,
		firstCheckpointMS:  -1,
		maxCheckpointGapMS: -1,
		acked:              make(map[int64]bool),
		lastSent:           make([]time.Time, len(frames)),
		resendPending:      make(map[int64]bool),
		srTimes:            make(map[uint32]time.Time),
	}
	m := &mediaStreamer{
		conn:      conn,
		ssrc:      ssrc,
		seq:       uint16(time.Now().UnixNano()),
		encrypted: encrypted,
		state:     st,
	}

	evidence("source", "packets=%d nominal_rtp_step=%d first_rtp=0 last_rtp=%d",
		len(frames), mediaRTPStep, wireTime(len(frames)-1))

	// The measurement start must precede the read goroutine so every feedback
	// arrival is expressed relative to it.
	if *clickMode {
		stop, err := startReference(delay)
		if err != nil {
			evidence("reference", "failed=true")
			return err
		}
		defer stop()
	}
	m.start = time.Now()
	if continuousReference {
		m.start = continuousReferenceBase.Add(time.Duration(continuousReferenceIndex-1) * referencePeriodS * time.Second)
	}
	var send *bufio.Writer
	var diag *bufio.Writer
	if *runDir != "" {
		open := func(name, cols string) (*os.File, *bufio.Writer, error) {
			f, e := os.Create(filepath.Join(*runDir, name+".csv"))
			if e != nil {
				return nil, nil, e
			}
			w := bufio.NewWriter(f)
			if _, e = fmt.Fprintln(w, cols); e != nil {
				_ = f.Close()
				return nil, nil, e
			}
			return f, w, nil
		}
		closeBuf := func(f *os.File, w *bufio.Writer) {
			if e := w.Flush(); e != nil && retErr == nil {
				retErr = e
			}
			if e := f.Close(); e != nil && retErr == nil {
				retErr = e
			}
		}
		if *mode26 != "" {
			if mediaFrameInterval != 10*time.Millisecond || *gap || *dropCount != 0 || (*mode26 != "observe" && *mode26 != "auto" && *mode26 != "dose") || (*mode26 == "dose" && (*dose26 < 1 || *dose26 > 4 || len(frames) < 830)) {
				return mediaErrInvalid
			}
			f, w, e := open("control", "action,source,elapsed_ns,before_ms,after_ms")
			if e != nil {
				return e
			}
			defer closeBuf(f, w)
			st.ctrl = &control26{mode: *mode26, high: 66.382812 + float64(delay-*early), target: delay, early: *early, sr: *srOffsetMS, source: make([]int, len(frames)), inverse: make(map[uint32]int64), log: w}
			st.ctrl.record("initial", 0, 0, st.ctrl.high)
		}
		var srFile, sendFile, eventsFile, diagFile *os.File
		srFile, m.sr, err = open("sr", "unix_ns,mono_ns,ntp,rtp64")
		if err != nil {
			return err
		}
		defer closeBuf(srFile, m.sr)
		sendFile, send, err = open("send", "frame,rtp64,late_us,send_return_ns")
		if err != nil {
			return err
		}
		defer closeBuf(sendFile, send)
		eventsFile, st.events, err = open("events", "frame,kind,value,rtp,wire,base_ms,delta_ms,arrival_rel_ns,duplicate")
		if err != nil {
			return err
		}
		defer closeBuf(eventsFile, st.events)
		diagFile, diag, err = open("diag", "frame,rtt_us,rtt_samples,feedback_age_us,ack_gap,gc_count,gc_pause_us")
		if err != nil {
			return err
		}
		defer closeBuf(diagFile, diag)
		st.late = map[int64]int{}
		if err = os.WriteFile(filepath.Join(*runDir, "ready"), nil, 0600); err != nil {
			return err
		}
		for {
			raw, e := os.ReadFile(filepath.Join(*runDir, "start"))
			if e == nil {
				u, e := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
				if e != nil {
					return e
				}
				t := time.Now()
				m.start = t.Add(time.Duration(u - t.UnixNano()))
				if time.Until(m.start) < 0 || time.Until(m.start) > 15*time.Second {
					return mediaErrInvalid
				}
				time.Sleep(time.Until(m.start))
				break
			}
			if !os.IsNotExist(e) || time.Since(m.start) > 15*time.Second {
				return mediaErrInvalid
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	st.start = m.start

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		mediaReadLoop(conn, st, ssrc, receiverSSRC, delay, done)
	}()

	defer m.emitSummary()
	defer func() {
		close(done)
		_ = conn.SetReadDeadline(time.Now())
		wg.Wait()
	}()

	mediaReportInterval := time.Duration(*srInterval) * time.Millisecond
	if *srMode == "on" {
		if err := m.sendSR(m.start); err != nil {
			return err
		}
	}
	nextSR := m.start.Add(mediaReportInterval)
	nextDiag := m.start
	lastDiagFrame := int64(-1)
	var gc debug.GCStats
	stallMap := map[int]int{}
	if *stallsFlag != "" {
		for _, part := range strings.Split(*stallsFlag, ",") {
			kv := strings.Split(strings.TrimSpace(part), ":")
			if len(kv) == 2 {
				fi, e1 := strconv.Atoi(kv[0])
				ms, e2 := strconv.Atoi(kv[1])
				if e1 == nil && e2 == nil && ms > 0 {
					stallMap[fi] = ms
				}
			}
		}
	}
	if os.Getenv("STALL") == "1" {
		stallMap[400] = 54
	}
	totalSend := len(frames)
	if *dropAt >= 0 && *dropCount > 0 && *dropAt+*dropCount < len(frames) {
		totalSend = len(frames) - *dropCount
	}
	skipped := 0
	for i := 0; i < totalSend; i++ {
		srcIdx := i + skipped
		target := m.start.Add(time.Duration(srcIdx) * mediaFrameInterval)
  if *mapping!="" {target=m.start.Add(time.Duration((consumed(i+1)-480)*1000000000+47999)/48000)}
		if i >= 100 {
			target = target.Add(time.Duration(*early) * time.Millisecond)
		}
		if *dropAt >= 0 && *dropCount > 0 && i >= *dropAt {
			srcIdx = i + *dropCount
			target = target.Add(time.Duration(*dropCount) * mediaFrameInterval)
		}
		if ms, ok := stallMap[srcIdx]; ok {
			time.Sleep(time.Until(target.Add(time.Duration(ms) * time.Millisecond)))
		}
		if wait := time.Until(target); wait > 0 {
			time.Sleep(wait)
		}
		now := time.Now()
		if *srMode == "on" && !now.Before(nextSR) {
			if err := m.sendSR(now); err != nil {
				return err
			}
			for !nextSR.After(now) {
				nextSR = nextSR.Add(mediaReportInterval)
			}
		}
		if c := st.ctrl; c != nil {
			st.mu.Lock()
			skip := c.skip(srcIdx, frames[srcIdx], now.Sub(m.start).Nanoseconds())
			if !skip {
				c.source[i] = srcIdx
				c.inverse[uint32(st.timestamp(i))] = int64(i)
			}
			e := c.err
			st.mu.Unlock()
			if e != nil {
				return e
			}
			if skip {
				skipped++
				totalSend--
				i--
				continue
			}
		}
		nonce := make([]byte, aes.BlockSize)
		binary.BigEndian.PutUint32(nonce[8:], uint32(i))
		for j := range nonce {
			nonce[j] ^= iv[j]
		}
		b := append(encrypted[i%256][:0], frames[srcIdx]...)
		cipher.NewCTR(block, nonce).XORKeyStream(b, b)
		encrypted[i%256] = b
		if err := m.sendRTP(i, false); err != nil {
			return err
		}
		var late time.Duration
		if send != nil {
			sentNS := monotonicNS()
			late = time.Since(target)
			if _, err = fmt.Fprintf(send, "%d,%d,%d,%d\n", i, st.timestamp(i), late.Microseconds(), sentNS); err != nil {
				return err
			}
		}
		if diag != nil {
			sampleAt := time.Now()
			periodic := !sampleAt.Before(nextDiag)
			if periodic || late > mediaDiagLateLimit {
				if periodic {
					for !nextDiag.After(sampleAt) {
						nextDiag = nextDiag.Add(mediaDiagInterval)
					}
				}
				if lastDiagFrame != int64(i) {
					st.mu.Lock()
					ck := st.checkpoint
					rtt := st.rawRTT
					rttSamples := st.rttSamples
					lastFeedback := st.lastCheckpointAt
					st.mu.Unlock()
					feedbackAgeUS := int64(-1)
					if !lastFeedback.IsZero() {
						feedbackAgeUS = sampleAt.Sub(lastFeedback).Microseconds()
						if feedbackAgeUS < 0 {
							feedbackAgeUS = 0
						}
					}
					debug.ReadGCStats(&gc)
					gcCount, gcPauseUS := gc.NumGC, gc.PauseTotal.Microseconds()
					if _, err = fmt.Fprintf(diag, "%d,%d,%d,%d,%d,%d,%d\n",
						i, int64(rtt/time.Microsecond), rttSamples, feedbackAgeUS,
						int64(i)-ck, gcCount, gcPauseUS); err != nil {
						return err
					}
					lastDiagFrame = int64(i)
				}
			}
		}
		if send != nil && *stopEarly && i%5 == 0 {
			st.mu.Lock()
			ck := st.checkpoint
			bad := false
			for w := range st.late {
				if st.late[w] >= 3 && st.late[w-1] >= 3 {
					bad = true
				}
			}
			st.mu.Unlock()
			gap := int64(i) - ck
			if bad || gap >= 256 {
				evidence("stop", "late_windows=%t ack_gap=%d", bad, gap)
				if bad {
					return mediaErrLateWindows
				}
				return mediaErrAckGap
			}
		}
		if *clickMode && i > 0 && i%100 == 0 {
			evidence("click", "frame=%d target_ms=%d send_late_us=%d", i, delay, time.Since(target).Microseconds())
		}
		if err := m.drainResends(); err != nil {
			return err
		}
		if err := m.readFailure(); err != nil {
			return err
		}
	}

	drainStart := time.Now()
	for {
		if err := m.drainResends(); err != nil {
			return err
		}
		if err := m.readFailure(); err != nil {
			return err
		}
		st.mu.Lock()
		ck := st.checkpoint
		waitingForEvents := len(st.playDelays) > 0 && len(st.playDelays) < totalSend
		st.mu.Unlock()
		if ck >= int64(totalSend-1) {
			if waitingForEvents && time.Since(drainStart) < 750*time.Millisecond {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			break
		}
		if time.Since(drainStart) > mediaDrainTimeout {
			return mediaErrDrain
		}
		now := time.Now()
		if *srMode == "on" && !now.Before(nextSR) {
			if err := m.sendSR(now); err != nil {
				return err
			}
			for !nextSR.After(now) {
				nextSR = nextSR.Add(mediaReportInterval)
			}
		}
		time.Sleep(5 * time.Millisecond)
	}

	st.mu.Lock()
	ck := st.checkpoint
	inflight := int64(totalSend) - (ck + 1)
	for f := ck + 1; f < int64(totalSend); f++ {
		if st.acked[f] {
			inflight--
		}
	}
	st.mu.Unlock()
	if st.ctrl != nil {
		st.mu.Lock()
		e := st.ctrl.err
		st.mu.Unlock()
		if e != nil {
			return e
		}
	}
	if inflight < 0 {
		inflight = 0
	}
	evidence("send_complete", "enqueued=%d in_flight=%d", totalSend, inflight)
	return nil
}

func (m *mediaStreamer) write(packet []byte) error {
	n, err := m.conn.Write(packet)
	if err != nil || n != len(packet) {
		return mediaErrWrite
	}
	return nil
}

func (m *mediaStreamer) sendSR(now time.Time) error {
	ntp := mediaNTP(now)
	m.state.mu.Lock()
	m.state.srTimes[uint32(ntp>>16)] = now
	m.state.mu.Unlock()
	rtp := uint64(now.Sub(m.start))*48000/uint64(time.Second) + uint64(*srOffsetMS)*48
	if *delayedSR && now.Sub(m.start)<10*time.Second {rtp-=uint64(*srOffsetMS)*48}
 rtpTimestamp := uint32(rtp)
	if m.sr != nil {
		if _, e := fmt.Fprintf(m.sr, "%d,%d,%d,%d\n", now.UnixNano(), now.Sub(m.start).Nanoseconds(), ntp, rtp); e != nil {
			return e
		}
	}
	return m.write(mediaBuildSR(m.ssrc, ntp, rtpTimestamp,
		uint32(m.packetsSent), uint32(m.octetsSent)))
}

func (st *mediaState) timestamp(i int) int64 {
 if *mapping=="mapped" || (*mapping=="jump" && i>=619) {return consumed(i)}
	if st.ctrl != nil {
		return int64(st.ctrl.source[i]) * mediaRTPStep
	}
	return wireTime(i)
}
func (m *mediaStreamer) sendRTP(frame int, retransmit bool) error {
	if !retransmit {
		m.state.mu.Lock()
		m.state.lastEnqueued = int64(frame)
		m.state.mu.Unlock()
	}
	if retransmit && int64(frame)+256 <= m.state.lastEnqueued {
		return mediaErrDrain
	}
	packet := mediaBuildRTP(m.seq, m.ssrc, frame,
		uint32(m.state.timestamp(frame)), m.encrypted[frame%256])
	m.seq++
	if err := m.write(packet); err != nil {
		return err
	}
	sent := time.Now()
	m.state.mu.Lock()
	m.state.lastSent[frame] = sent
	m.state.mu.Unlock()
	m.packetsSent++
	m.octetsSent += int64(len(m.encrypted[frame%256]))
	if retransmit {
		m.retransmits++
	}
	return nil
}

func (m *mediaStreamer) drainResends() error {
	m.state.mu.Lock()
	req := m.state.resend
	m.state.resend = nil
	m.state.mu.Unlock()

	for _, frame := range req {
		m.state.mu.Lock()
		ok := frame >= 0 && frame <= m.state.lastEnqueued &&
			frame > m.state.checkpoint && !m.state.acked[frame]
		if !ok {
			m.state.resendPending[frame] = false
			m.state.mu.Unlock()
			continue
		}
		m.state.mu.Unlock()

		if err := m.sendRTP(int(frame), true); err != nil {
			return err
		}

		m.state.mu.Lock()
		m.state.resendPending[frame] = false
		m.state.mu.Unlock()
	}
	return nil
}

func (m *mediaStreamer) readFailure() error {
	m.state.mu.Lock()
	err := m.state.readErr
	m.state.mu.Unlock()
	return err
}

func (m *mediaStreamer) emitSummary() {
	evidence("media_rtcp", "%s", m.summaryFields())
}

func (m *mediaStreamer) summaryFields() string {
	st := m.state
	st.mu.Lock()
	reports := st.checkpointCount
	first, last := st.delayFirst, st.delayLast
	minimum, maximum := st.delayMin, st.delayMax
	samples := st.rttSamples
	rtt := st.rtt
	firstCheckpoint := st.firstCheckpointMS
	maxGap := st.maxCheckpointGapMS
	jumps := st.checkpointJumps
	jumpsFirst := append([]mediaCheckpointJump(nil), st.checkpointJumpsFirst...)
	unacked := int64(0)
	if st.lastEnqueued >= 0 {
		for frame := st.checkpoint + 1; frame <= st.lastEnqueued; frame++ {
			if !st.acked[frame] {
				unacked++
			}
		}
	}
	eventFrames := len(st.eventFrames)
	playFrames := len(st.eventSeen[0])
	decodeFrames := len(st.eventSeen[1])
	packetFrames := len(st.eventSeen[2])
	ackFrames := len(st.eventSeen[3])
	playDuplicates := st.playDuplicates
	playPositive := st.playPositive
	playDelays := append([]int(nil), st.playDelays...)
	st.mu.Unlock()

	available := 0
	if samples > 0 {
		available = 1
	}
	elapsed := int64(time.Since(m.start) / time.Millisecond)
	playMin, playMax, playP95 := "NA", "NA", "NA"
	if len(playDelays) > 0 {
		sort.Ints(playDelays)
		idx := (len(playDelays)*95+99)/100 - 1
		playMin = strconv.Itoa(playDelays[0])
		playMax = strconv.Itoa(playDelays[len(playDelays)-1])
		playP95 = strconv.Itoa(playDelays[idx])
	}
	return fmt.Sprintf(
		"checkpoint_reports=%d delay_first_ms=%d delay_last_ms=%d delay_min_ms=%d delay_max_ms=%d retransmits=%d rtt_available=%d rtt_samples=%d rtt_us=%d first_feedback_ms=%d max_feedback_gap_ms=%d delay_changes=%d delay_changes_listed=%d delay_changes_first16=%s elapsed_ms=%d unacked_frames=%d event_total_frames=%d event_play_unique_frames=%d event_decode_unique_frames=%d event_packet_unique_frames=%d event_ack_unique_frames=%d event_play_duplicates=%d event_play_delay_min_ms=%s event_play_delay_max_ms=%s event_play_delay_p95_ms=%s event_play_delay_positive_frames=%d",
		reports, first, last, minimum, maximum, m.retransmits, available, samples,
		int64(rtt/time.Microsecond), firstCheckpoint, maxGap, jumps, len(jumpsFirst),
		mediaFormatJumps(jumpsFirst), elapsed, unacked,
		eventFrames, playFrames, decodeFrames, packetFrames, ackFrames,
		playDuplicates, playMin, playMax, playP95, playPositive)
}

func mediaFormatJumps(jumps []mediaCheckpointJump) string {
	if len(jumps) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(jumps))
	for _, jump := range jumps {
		parts = append(parts, strconv.FormatInt(jump.elapsedMS, 10)+":"+strconv.FormatInt(jump.frame, 10)+":"+
			strconv.FormatInt(jump.from, 10)+":"+strconv.FormatInt(jump.to, 10))
	}
	return strings.Join(parts, ",")
}

func mediaReadLoop(conn *net.UDPConn, st *mediaState, ssrc, receiverSSRC uint32, delay int, done <-chan struct{}) {
	buf := make([]byte, 2048)
	for {
		select {
		case <-done:
			return
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		n, err := conn.Read(buf)
		if err != nil {
			select {
			case <-done:
				return
			default:
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			st.mu.Lock()
			if st.readErr == nil {
				st.readErr = mediaErrRead
			}
			st.mu.Unlock()
			return
		}
		if n <= 0 {
			continue
		}
		arrival := time.Now()
		st.mu.Lock()
		mediaParseCompound(st, buf[:n], arrival, ssrc, receiverSSRC, delay)
		st.mu.Unlock()
	}
}

func mediaParseCompound(st *mediaState, packet []byte, arrival time.Time, ssrc, receiverSSRC uint32, delay int) {
	for len(packet) >= 4 {
		if packet[0]>>6 != 2 {
			return
		}
		padded := packet[0]&0x20 != 0
		payloadType := packet[1]
		switch payloadType {
		case 200, 201, 202, 204, 206, 207:
		default:
			return
		}
		size := int(binary.BigEndian.Uint16(packet[2:4])) * 4
		if len(packet) < 4+size {
			return
		}
		body := packet[4 : 4+size]
		if padded {
			if len(body) == 0 {
				return
			}
			padLen := int(body[len(body)-1])
			if padLen == 0 || padLen > len(body) {
				return
			}
			body = body[:len(body)-padLen]
		}
		if payloadType != 204 && len(st.lastSent) > 0 && st.checkpoint == int64(len(st.lastSent)-1) {
			packet = packet[4+size:]
			continue
		}
		switch payloadType {
		case 201:
			mediaParseReceiverReport(st, body, arrival, ssrc, receiverSSRC, delay)
		case 204:
			if packet[0]&0x1f == 2 {
				mediaParseReceiverEvents(st, body, receiverSSRC, arrival.Sub(st.start).Nanoseconds())
			}
		case 206:
			if packet[0]&0x1f == 15 {
				mediaParseCastFeedback(st, body, arrival, ssrc, receiverSSRC)
			}
		}
		packet = packet[4+size:]
	}
}

func mediaParseReceiverReport(st *mediaState, body []byte, arrival time.Time, ssrc, receiverSSRC uint32, delay int) {
	if len(body) < 4 || binary.BigEndian.Uint32(body[:4]) != receiverSSRC {
		return
	}
	for off := 4; off+24 <= len(body); off += 24 {
		if binary.BigEndian.Uint32(body[off:off+4]) != ssrc {
			continue
		}
		lastReport := binary.BigEndian.Uint32(body[off+16 : off+20])
		delayUnits := binary.BigEndian.Uint32(body[off+20 : off+24])
		if lastReport == 0 {
			continue
		}
		sent, ok := st.srTimes[lastReport]
		if !ok {
			continue
		}
		nonNetwork := time.Duration(uint64(delayUnits) * uint64(time.Second) / 65536)
		measurement := arrival.Sub(sent) - nonNetwork
		st.rawRTT = measurement
		if measurement < mediaMinRTT {
			measurement = mediaMinRTT
		}
		if delay > 0 {
			limit := time.Duration(delay) * time.Millisecond
			if measurement > limit {
				measurement = limit
			}
		}
		st.rtt = measurement
		st.rttSamples++
	}
}

func mediaParseCastFeedback(st *mediaState, body []byte, arrival time.Time, ssrc, receiverSSRC uint32) {
	if len(body) < 16 {
		return
	}
	if binary.BigEndian.Uint32(body[:4]) != receiverSSRC ||
		binary.BigEndian.Uint32(body[4:8]) != ssrc ||
		binary.BigEndian.Uint32(body[8:12]) != 0x43415354 {
		return
	}
	if st.lastEnqueued < 0 {
		return
	}

	checkpoint := mediaExpandLE(st.lastEnqueued, int64(body[12]))
	if checkpoint < -1 {
		return
	}
	if st.haveCheckpoint && checkpoint < st.checkpoint {
		return
	}

	lossCount := int(body[13])
	if len(body) < 16+lossCount*4 {
		return
	}
	playoutDelay := int(binary.BigEndian.Uint16(body[14:16]))

	elapsedMS := mediaSinceStartMS(st.start, arrival)
	if !st.haveFirstCheckpoint {
		st.haveFirstCheckpoint = true
		st.firstCheckpointMS = elapsedMS
		st.maxCheckpointGapMS = -1
	} else if !st.lastCheckpointAt.IsZero() {
		gapMS := int64(arrival.Sub(st.lastCheckpointAt) / time.Millisecond)
		if gapMS >= 0 && (st.maxCheckpointGapMS < 0 || gapMS > st.maxCheckpointGapMS) {
			st.maxCheckpointGapMS = gapMS
		}
	}
	st.lastCheckpointAt = arrival

	if st.haveCheckpoint && playoutDelay != st.delayLast {
		st.checkpointJumps++
		if len(st.checkpointJumpsFirst) < 16 {
			st.checkpointJumpsFirst = append(st.checkpointJumpsFirst, mediaCheckpointJump{
				elapsedMS: elapsedMS,
				frame:     checkpoint, from: int64(st.delayLast),
				to: int64(playoutDelay),
			})
		}
	}
	if checkpoint > st.checkpoint {
		st.checkpoint = checkpoint
	}
	st.haveCheckpoint = true
	st.checkpointCount++
	if st.delayFirst < 0 {
		st.delayFirst = playoutDelay
		st.delayMin = playoutDelay
		st.delayMax = playoutDelay
	} else {
		if playoutDelay < st.delayMin {
			st.delayMin = playoutDelay
		}
		if playoutDelay > st.delayMax {
			st.delayMax = playoutDelay
		}
	}
	st.delayLast = playoutDelay

	fields := body[16:]

	for i := 0; i < lossCount; i++ {
		frame := mediaExpandGT(checkpoint, int64(fields[0]))
		packetID := binary.BigEndian.Uint16(fields[1:3])
		if packetID == mediaAllPacketsLost || packetID == 0 {
			st.requestResendLocked(frame, arrival, st.rtt)
		}
		fields = fields[4:]
	}

	if len(fields) < 6 || binary.BigEndian.Uint32(fields[:4]) != 0x43535432 {
		return
	}
	octets := int(fields[5])
	fields = fields[6:]
	if len(fields) < octets {
		return
	}
	start := checkpoint + 2
	for i := 0; i < octets; i++ {
		bits := fields[i]
		for bit := 0; bit < 8; bit++ {
			if bits&(1<<uint(bit)) != 0 {
				frame := start + int64(i*8+bit)
				if frame >= 0 && frame <= st.lastEnqueued {
					st.acked[frame] = true
				}
			}
		}
	}
}

func mediaParseReceiverEvents(st *mediaState, body []byte, receiverSSRC uint32, arrivalNS int64) {
	if len(body) < 8 ||
		binary.BigEndian.Uint32(body[:4]) != receiverSSRC ||
		binary.BigEndian.Uint32(body[4:8]) != 0x43415354 {
		return
	}
	for off := 8; off < len(body); {
		if len(body)-off < 8 {
			return
		}
		count := int(body[off+4]) + 1
		if len(body)-off < 8+count*4 {
			return
		}
		off += 8 + count*4
	}
	for off := 8; off < len(body); {
		count := int(body[off+4]) + 1
		events := body[off+8 : off+8+count*4]
		base := binary.BigEndian.Uint32(body[off+4:off+8]) & 0xffffff
		timestamp := binary.BigEndian.Uint32(body[off : off+4])
		off += 8 + count*4
		frame, ok := wireFrame(timestamp)
		if st.ctrl != nil {
			frame, ok = st.ctrl.inverse[timestamp]
		}
		if !ok || st.lastEnqueued < 0 || frame > st.lastEnqueued {
			continue
		}
		for i := 0; i < count; i++ {
			event := events[i*4 : i*4+4]
			value := int(int16(binary.BigEndian.Uint16(event[:2])))
			kindField := binary.BigEndian.Uint16(event[2:4])
			kind, ok := mediaReceiverEventKind(kindField >> 12)
			if !ok {
				continue
			}
			if st.eventFrames == nil {
				st.eventFrames = make(map[int64]bool)
			}
			if st.eventSeen[kind] == nil {
				st.eventSeen[kind] = make(map[int64]bool)
			}
			st.eventFrames[frame] = true
			if st.events != nil {
				fmt.Fprintf(st.events, "%d,%d,%d,%d,%d,%d,%d,%d,%t\n", frame, kind, value, timestamp, kindField>>12, base, kindField&4095, arrivalNS, st.eventSeen[kind][frame])
			}
			if st.eventSeen[kind][frame] {
				if kind == 0 {
					st.playDuplicates++
				}
				continue
			}
			st.eventSeen[kind][frame] = true
			if st.events != nil {

				if kind == 0 && value > 0 {
					st.late[frame*mediaRTPStep/480000]++
				}
			}
			if kind == 0 {
				if st.ctrl != nil {
					st.ctrl.observe(st.ctrl.source[frame], value, arrivalNS)
				}
				st.playDelays = append(st.playDelays, value)
				if value > 0 {
					st.playPositive++
				}
			}
		}
	}
}

func mediaReceiverEventKind(eventType uint16) (int, bool) {
	switch eventType {
	case 2, 12:
		return 0, true
	case 3, 13:
		return 1, true
	case 4, 14:
		return 2, true
	case 1, 11:
		return 3, true
	default:
		return 0, false
	}
}

func (st *mediaState) requestResendLocked(frame int64, arrival time.Time, rtt time.Duration) {
	if frame < 0 || frame > st.lastEnqueued || frame <= st.checkpoint {
		return
	}
	if frame >= int64(len(st.lastSent)) || st.resendPending[frame] || st.acked[frame] {
		return
	}
	sent := st.lastSent[frame]
	if sent.IsZero() || sent.After(arrival.Add(-rtt)) {
		return
	}
	st.resendPending[frame] = true
	st.resend = append(st.resend, frame)
}

func mediaSinceStartMS(start, arrival time.Time) int64 {
	if start.IsZero() || arrival.Before(start) {
		return -1
	}
	return int64(arrival.Sub(start) / time.Millisecond)
}

func mediaExpandLE(maximum, lower int64) int64 {
	result := (maximum &^ 255) | lower
	if result > maximum {
		result -= 256
	}
	return result
}

func mediaExpandGT(base, lower int64) int64 {
	return mediaExpandLE(base+256, lower)
}

func mediaBuildRTP(seq uint16, ssrc uint32, frame int, rtpTimestamp uint32, payload []byte) []byte {
	packet := make([]byte, mediaRTPHeaderSize+len(payload))
	packet[0] = 0x80
	packet[1] = mediaMarkerBit | mediaPayloadType
	binary.BigEndian.PutUint16(packet[2:4], seq)
	binary.BigEndian.PutUint32(packet[4:8], rtpTimestamp)
	binary.BigEndian.PutUint32(packet[8:12], ssrc)
	packet[12] = 0xc0
	packet[13] = byte(frame)
	binary.BigEndian.PutUint16(packet[14:16], 0)
	binary.BigEndian.PutUint16(packet[16:18], 0)
	packet[18] = byte(frame)
	copy(packet[mediaRTPHeaderSize:], payload)
	return packet
}

func mediaBuildSR(ssrc uint32, ntp uint64, rtpTimestamp, packets, octets uint32) []byte {
	packet := make([]byte, 28)
	packet[0] = 0x80
	packet[1] = 200
	binary.BigEndian.PutUint16(packet[2:4], 6)
	binary.BigEndian.PutUint32(packet[4:8], ssrc)
	binary.BigEndian.PutUint64(packet[8:16], ntp)
	binary.BigEndian.PutUint32(packet[16:20], rtpTimestamp)
	binary.BigEndian.PutUint32(packet[20:24], packets)
	binary.BigEndian.PutUint32(packet[24:28], octets)
	return packet
}

func mediaNTP(now time.Time) uint64 {
	seconds := uint64(now.Unix() + mediaNTPUnixOffset)
	fraction := uint64(now.Nanosecond()) * (uint64(1) << 32) / 1000000000
	return seconds<<32 | fraction
}
