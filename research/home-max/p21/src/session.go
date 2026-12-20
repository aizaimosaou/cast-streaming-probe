package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	sessConnectionNS = "urn:x-cast:com.google.cast.tp.connection"
	sessHeartbeatNS  = "urn:x-cast:com.google.cast.tp.heartbeat"
	sessReceiverNS   = "urn:x-cast:com.google.cast.receiver"
	sessWebrtcNS     = "urn:x-cast:com.google.cast.webrtc"

	sessSenderID            = "sender-0"
	sessReceiverID          = "receiver-0"
	sessPlatformTransportID = "transport-0"
	sessBroadcastID         = "*"

	sessAudioOnlyAppID = "85CDB22F"
	sessAdaptiveExt    = "adaptive_playout_delay"
	sessUserAgent      = "HomeMaxProbe/" + wizardVersion

	sessReqGetStatus = 1
	sessReqLaunch    = 2
	sessReqStop      = 3

	sessSampleRate    = 48000
	sessChannels      = 2
	sessPayloadType   = 96
	sessAudioBitRate  = 192 * 1000
	sessOfferSequence = 1
)

var (
	errSessConnect   = errors.New("cast connect failed")
	errSessStatus    = errors.New("cast status failed")
	errSessLaunch    = errors.New("cast launch failed")
	errSessOffer     = errors.New("cast offer failed")
	errSessAnswer    = errors.New("cast answer failed")
	errSessInvalid   = errors.New("cast answer invalid")
	errSessMedia     = errors.New("cast media failed")
	errSessHeartbeat = errors.New("cast heartbeat failed")
	errSessLink      = errors.New("cast connection lost")
	errSessNoPong    = errors.New("cast no pong")
	errSessRandom    = errors.New("cast random failed")
)

func session(ctx context.Context, c *tls.Conn, ip net.IP, frames [][]byte, delay int, adaptive bool, phase *string) error {
	var pongs atomic.Int64

	if err := sessConnect(c, sessReceiverID, &pongs); err != nil {
		return err
	}
	evidence("connected", "device_auth=ok policy=audio_only")

	*phase = "launch"
	sessionID, transportID, err := sessLaunch(c, &pongs)
	if err != nil {
		return err
	}

	defer sessSendClose(c, sessReceiverID)
	defer sessSendStop(c, sessionID)
	*phase = "connect"
	if err := sessConnect(c, transportID, &pongs); err != nil {
		return err
	}

	defer sessSendClose(c, transportID)
	*phase = "negotiation"
	ssrc, receiverSSRC, udpPort, key, iv, err := sessNegotiate(c, transportID, delay, adaptive, &pongs)
	if err != nil {
		return err
	}

	*phase = "media"
	c.SetDeadline(time.Now().Add(24*time.Second + time.Duration(len(frames))*mediaFrameInterval))
	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: ip, Port: udpPort})
	if err != nil {
		return stageDiag(errSessMedia, diagMediaDialFailed)
	}

	stopUDP := closeOnCancel(ctx, func() { _ = conn.Close() })
	defer stopUDP()

	streamErr := make(chan error, 1)
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		streamErr <- stream(conn, ssrc, receiverSSRC, key, iv, frames, delay)
	}()

	readerErr := make(chan error, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		if err := sessReadLoop(c, &pongs); err != nil {
			readerErr <- err
		}
	}()
	defer func() {
		_ = conn.Close()
		_ = c.SetReadDeadline(time.Now())
		if ctx.Err() != nil {
			_ = c.SetDeadline(time.Now())
		}
		<-streamDone
		<-readerDone
	}()

	if err := sessSendPing(c); err != nil {
		return stageDiag(errSessHeartbeat, diagHeartbeatWriteFailed)
	}

	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()

	var mediaErr error
loop:
	for {
		select {
		case mediaErr = <-streamErr:
			break loop
		case <-ticker.C:
			if err := sessSendPing(c); err != nil {
				return stageDiag(errSessHeartbeat, diagHeartbeatWriteFailed)
			}
		case <-readerErr:
			return stageDiag(errSessLink, diagConnectionLost)
		case <-ctx.Done():
			return stageDiag(errSessLink, diagSessionCanceled)
		}
	}

	pongCount := pongs.Load()
	evidence("heartbeat", "pongs=%d", pongCount)

	if mediaErr != nil {
		return mediaDiag(mediaErr)
	}
	if pongCount == 0 {
		return stageDiag(errSessNoPong, diagNoPong)
	}
	return nil
}

func sessConnect(c *tls.Conn, dst string, pongs *atomic.Int64) error {
	if err := sessWrite(c, sessSenderID, dst, sessConnectionNS, sessConnectPayload()); err != nil {
		return stageDiag(errSessConnect, diagConnectWriteFailed)
	}
	for {
		p, obj, err := sessRecv(c, pongs)
		if err != nil {
			return stageDiag(errSessConnect, diagConnectReadFailed)
		}
		if p.binary || obj == nil || p.ns != sessConnectionNS {
			continue
		}
		switch sessStr(obj, "type") {
		case "CONNECTED":
			return nil
		case "CLOSE":
			return stageDiag(errSessConnect, diagConnectClosed)
		}
	}
}

func sessConnectPayload() map[string]any {
	return map[string]any{
		"type":                "CONNECT",
		"protocolVersionList": []int{0, 1, 2, 3},
		"userAgent":           sessUserAgent,
		"connType":            0,
		"origin":              map[string]any{},
		"senderInfo": map[string]any{
			"sdkType":        2,
			"version":        sessUserAgent,
			"browserVersion": sessUserAgent,
			"platform":       sessPlatform(),
			"connectionType": 1,
		},
	}
}

func sessPlatform() int {
	switch runtime.GOOS {
	case "windows":
		return 3
	case "linux":
		return 6
	default:
		return 0
	}
}

func sessLaunch(c *tls.Conn, pongs *atomic.Int64) (string, string, error) {
	getStatus := map[string]any{"type": "GET_STATUS", "requestId": sessReqGetStatus}
	if err := sessWrite(c, sessSenderID, sessReceiverID, sessReceiverNS, getStatus); err != nil {
		return "", "", stageDiag(errSessStatus, diagStatusWriteFailed)
	}

	launched := false
	for {
		p, obj, err := sessRecv(c, pongs)
		if err != nil {
			return "", "", stageDiag(errSessStatus, diagStatusReadFailed)
		}
		if p.binary || obj == nil || p.ns != sessReceiverNS {
			continue
		}

		switch sessStr(obj, "type") {
		case "RECEIVER_STATUS":
			if !launched {
				requestID, hasRequestID := sessInt(obj, "requestId")
				if !hasRequestID || requestID != sessReqGetStatus {
					continue
				}
				sessObserveVolume(obj)
				evidence("receiver_status", "request_id=%d", requestID)
				launched = true
				launch := map[string]any{
					"type":              "LAUNCH",
					"requestId":         sessReqLaunch,
					"appId":             sessAudioOnlyAppID,
					"language":          "en-US",
					"supportedAppTypes": []string{"WEB"},
				}
				if err := sessWrite(c, sessSenderID, sessReceiverID, sessReceiverNS, launch); err != nil {
					return "", "", stageDiag(errSessLaunch, diagLaunchWriteFailed)
				}
				continue
			}
			sessionID, transportID, found, valid := sessRunningApp(obj)
			if found && !valid {
				return "", "", stageDiag(errSessLaunch, diagLaunchInvalidApp)
			}
			if !found {
				continue
			}
			evidence("app_launched", "app_id=%s session_id_present=1 transport_id_present=1", sessAudioOnlyAppID)
			return sessionID, transportID, nil
		case "LAUNCH_ERROR":
			return "", "", diagLaunchError(obj)
		case "INVALID_REQUEST":
			return "", "", stageDiag(errSessLaunch, diagLaunchInvalidRequest)
		}
	}
}

func sessRunningApp(obj map[string]any) (string, string, bool, bool) {
	status, ok := sessMap(obj, "status")
	if !ok {
		return "", "", false, true
	}
	apps, ok := sessArray(status, "applications")
	if !ok {
		return "", "", false, true
	}
	for _, app := range apps {
		fields, ok := app.(map[string]any)
		if !ok {
			continue
		}
		if sessStr(fields, "appId") != sessAudioOnlyAppID {
			continue
		}
		sessionID := sessStr(fields, "sessionId")
		transportID := sessStr(fields, "transportId")
		if sessionID == "" || transportID == "" {
			return "", "", true, false
		}
		return sessionID, transportID, true, true
	}
	return "", "", false, true
}

func sessObserveVolume(obj map[string]any) {
	status, ok := sessMap(obj, "status")
	if !ok {
		evidence("receiver_volume", "level=missing muted=missing low=unknown")
		return
	}
	volume, ok := sessMap(status, "volume")
	if !ok {
		evidence("receiver_volume", "level=missing muted=missing low=unknown")
		return
	}

	levelText := "missing"
	level := 0.0
	haveLevel := false
	if value, ok := sessFloatValue(volume["level"]); ok {
		level = value
		haveLevel = true
		levelText = strconv.FormatFloat(value, 'f', -1, 64)
	}

	mutedText := "missing"
	muted := false
	haveMuted := false
	if value, ok := volume["muted"].(bool); ok {
		muted = value
		haveMuted = true
		if value {
			mutedText = "1"
		} else {
			mutedText = "0"
		}
	}

	lowText := "0"
	if (haveLevel && level < 0.5) || (haveMuted && muted) {
		lowText = "1"
	}
	evidence("receiver_volume", "level=%s muted=%s low=%s", levelText, mutedText, lowText)
}

func sessNegotiate(c *tls.Conn, transportID string, delay int, adaptive bool, pongs *atomic.Int64) (uint32, uint32, int, []byte, []byte, error) {
	ssrc, err := sessRandomSsrc()
	if err != nil {
		return 0, 0, 0, nil, nil, stageDiag(errSessRandom, diagRandomFailed)
	}

	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return 0, 0, 0, nil, nil, stageDiag(errSessRandom, diagRandomFailed)
	}
	iv := make([]byte, 16)
	if _, err := rand.Read(iv); err != nil {
		return 0, 0, 0, nil, nil, stageDiag(errSessRandom, diagRandomFailed)
	}

	audioStream := map[string]any{
		"index":                0,
		"type":                 "audio_source",
		"channels":             sessChannels,
		"rtpPayloadType":       sessPayloadType,
		"rtpProfile":           "cast",
		"ssrc":                 ssrc,
		"targetDelay":          delay,
		"aesKey":               hex.EncodeToString(key),
		"aesIvMask":            hex.EncodeToString(iv),
		"receiverRtcpEventLog": true,
		"timeBase":             "1/" + strconv.Itoa(sessSampleRate),
		"codecParameter":       "",
		"codecName":            "opus",
		"bitRate":              sessAudioBitRate,
	}
	if adaptive {
		audioStream["rtpExtensions"] = []string{sessAdaptiveExt}
	}

	offer := map[string]any{
		"type":   "OFFER",
		"seqNum": sessOfferSequence,
		"offer": map[string]any{
			"castMode":         "mirroring",
			"supportedStreams": []any{audioStream},
		},
	}

	if err := sessWrite(c, sessSenderID, transportID, sessWebrtcNS, offer); err != nil {
		return 0, 0, 0, nil, nil, stageDiag(errSessOffer, diagOfferWriteFailed)
	}
	evidence("offer_target", "targetDelay=%d", delay)
	evidence("offer_verified", "pure_audio=1 audio_streams=1 video_streams=0")
	requested := 0
	emitted := 0
	if adaptive {
		requested = 1
		emitted = 1
	}
	evidence("offer_extension", "requested=%d emitted=%d rtpExtensions_present=%d adaptive_playout_delay=%d",
		requested, emitted, emitted, emitted)

	for {
		p, obj, err := sessRecv(c, pongs)
		if err != nil {
			return 0, 0, 0, nil, nil, stageDiag(errSessAnswer, diagAnswerReadFailed)
		}
		if p.binary || obj == nil || p.ns != sessWebrtcNS {
			continue
		}
		if sessStr(obj, "type") != "ANSWER" {
			continue
		}

		sequence, ok := sessInt(obj, "seqNum")
		if !ok || sequence != sessOfferSequence {
			return 0, 0, 0, nil, nil, stageDiag(errSessInvalid, diagAnswerBadSequence)
		}
		if sessStr(obj, "result") != "ok" {
			return 0, 0, 0, nil, nil, diagAnswerRejected(obj)
		}

		answer, ok := sessMap(obj, "answer")
		if !ok {
			return 0, 0, 0, nil, nil, stageDiag(errSessInvalid, diagAnswerMissing)
		}

		udpPort, ok := sessInt(answer, "udpPort")
		if !ok || udpPort < 1 || udpPort > 65535 {
			return 0, 0, 0, nil, nil, stageDiag(errSessInvalid, diagAnswerBadUDPPort)
		}

		sendIndexes, ok := sessArray(answer, "sendIndexes")
		if !ok || len(sendIndexes) != 1 {
			return 0, 0, 0, nil, nil, stageDiag(errSessInvalid, diagAnswerBadSendIndex)
		}
		index, ok := sessIntValue(sendIndexes[0])
		if !ok || index != 0 {
			return 0, 0, 0, nil, nil, stageDiag(errSessInvalid, diagAnswerBadSendIndex)
		}

		ssrcs, ok := sessArray(answer, "ssrcs")
		if !ok || len(ssrcs) != 1 {
			return 0, 0, 0, nil, nil, stageDiag(errSessInvalid, diagAnswerBadSsrcs)
		}
		receiverSSRC, ok := sessUint32Value(ssrcs[0])
		if !ok {
			return 0, 0, 0, nil, nil, stageDiag(errSessInvalid, diagAnswerBadSsrcs)
		}

		extensions, hasExtensions := answer["rtpExtensions"]
		extensionsPresent, adaptivePresent := sessDescribeExtensions(extensions, hasExtensions)
		evidence("answer", "send_indexes=%s constraints_audio_maxDelay=%s rtpExtensions_present=%s adaptive_playout_delay=%s",
			sessDescribeInts(sendIndexes), sessAnswerMaxDelay(answer), extensionsPresent, adaptivePresent)

		return ssrc, receiverSSRC, int(udpPort), key, iv, nil
	}
}

func sessAnswerMaxDelay(answer map[string]any) string {
	constraints, ok := sessMap(answer, "constraints")
	if !ok {
		return "missing"
	}
	audio, ok := sessMap(constraints, "audio")
	if !ok {
		return "missing"
	}
	value, ok := audio["maxDelay"]
	if !ok || value == nil {
		return "missing"
	}
	if number, ok := sessIntValue(value); ok {
		return strconv.FormatInt(number, 10)
	}
	return "invalid"
}

func sessDescribeExtensions(value any, present bool) (string, string) {
	if !present || value == nil {
		return "missing", "missing"
	}
	extensions, ok := value.([]any)
	if !ok {
		return "invalid", "invalid"
	}
	adaptive := false
	for _, stream := range extensions {
		nested, ok := stream.([]any)
		if !ok {
			continue
		}
		for _, extension := range nested {
			if name, ok := extension.(string); ok && name == sessAdaptiveExt {
				adaptive = true
			}
		}
	}
	if adaptive {
		return "1", "1"
	}
	return "1", "0"
}

func sessDescribeInts(values []any) string {
	if len(values) == 0 {
		return "empty"
	}
	const maxReported = 16
	parts := make([]string, 0, len(values))
	for index, value := range values {
		if index == maxReported {
			parts = append(parts, "...")
			break
		}
		number, ok := sessIntValue(value)
		if !ok {
			return "invalid"
		}
		parts = append(parts, strconv.FormatInt(number, 10))
	}
	return strings.Join(parts, ",")
}

func sessRandomSsrc() (uint32, error) {
	var random [2]byte
	if _, err := rand.Read(random[:]); err != nil {
		return 0, err
	}
	value := uint32(random[0])<<8 | uint32(random[1])
	return 1 + value%50000, nil
}

func sessSendPing(c *tls.Conn) error {
	return sessWrite(c, sessSenderID, sessReceiverID, sessHeartbeatNS, map[string]any{"type": "PING"})
}

func sessSendStop(c *tls.Conn, sessionID string) {
	_ = sessWrite(c, sessSenderID, sessReceiverID, sessReceiverNS, map[string]any{
		"type":      "STOP",
		"requestId": sessReqStop,
		"sessionId": sessionID,
	})
}

func sessSendClose(c *tls.Conn, dst string) {
	_ = sessWrite(c, sessSenderID, dst, sessConnectionNS, map[string]any{"type": "CLOSE"})
}

func sessWrite(c *tls.Conn, src, dst, namespace string, message any) error {
	payload, err := json.Marshal(message)
	if err != nil {
		return errSessOffer
	}
	return writePacket(c, packet{src: src, dst: dst, ns: namespace, data: payload})
}

func sessRecv(c *tls.Conn, pongs *atomic.Int64) (packet, map[string]any, error) {
	p, err := readPacket(c)
	if err != nil {
		return packet{}, nil, err
	}
	if p.binary {
		return p, nil, nil
	}
	obj, ok := sessParse(p.data)
	if !ok {
		return p, nil, nil
	}
	if _, err := sessHandleHeartbeat(c, p, obj, pongs); err != nil {
		return packet{}, nil, err
	}
	return p, obj, nil
}

func sessReadLoop(c *tls.Conn, pongs *atomic.Int64) error {
	for {
		p, err := readPacket(c)
		if err != nil {
			return err
		}
		if p.binary {
			continue
		}
		obj, ok := sessParse(p.data)
		if !ok {
			continue
		}
		if _, err := sessHandleHeartbeat(c, p, obj, pongs); err != nil {
			return err
		}
	}
}

func sessHandleHeartbeat(c *tls.Conn, p packet, obj map[string]any, pongs *atomic.Int64) (bool, error) {
	if p.ns != sessHeartbeatNS {
		return false, nil
	}
	switch sessStr(obj, "type") {
	case "PING":
		src := p.dst
		if src == "" || src == sessBroadcastID {
			src = sessPlatformTransportID
		}
		pong := packet{src: src, dst: p.src, ns: sessHeartbeatNS, data: []byte(`{"type":"PONG"}`)}
		if err := writePacket(c, pong); err != nil {
			return true, err
		}
		return true, nil
	case "PONG":
		if pongs != nil {
			pongs.Add(1)
		}
		return true, nil
	}
	return false, nil
}

func sessParse(data []byte) (map[string]any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var obj map[string]any
	if err := decoder.Decode(&obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

func sessStr(obj map[string]any, key string) string {
	value, _ := obj[key].(string)
	return value
}

func sessMap(obj map[string]any, key string) (map[string]any, bool) {
	value, ok := obj[key]
	if !ok || value == nil {
		return nil, false
	}
	nested, ok := value.(map[string]any)
	return nested, ok
}

func sessArray(obj map[string]any, key string) ([]any, bool) {
	value, ok := obj[key]
	if !ok || value == nil {
		return nil, false
	}
	array, ok := value.([]any)
	return array, ok
}

func sessInt(obj map[string]any, key string) (int64, bool) {
	value, ok := obj[key]
	if !ok {
		return 0, false
	}
	return sessIntValue(value)
}

func sessIntValue(value any) (int64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := number.Int64()
	if err != nil {
		return 0, false
	}
	return parsed, true
}

func sessUint32Value(value any) (uint32, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := number.Int64()
	if err != nil || parsed < 0 || parsed > 0xFFFFFFFF {
		return 0, false
	}
	return uint32(parsed), true
}

func sessFloatValue(value any) (float64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := number.Float64()
	if err != nil {
		return 0, false
	}
	return parsed, true
}
