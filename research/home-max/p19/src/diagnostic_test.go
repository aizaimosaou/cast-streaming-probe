package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDiagnosticSanitizesTLSAndAuth(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	if got, want := diagnosticFields(diagDialError(refused)), "stage=tls reason=tls_dial_refused"; got != want {
		t.Fatalf("refused: got %q want %q", got, want)
	}

	timeout := &net.DNSError{Err: "sensitive", Name: "sensitive", IsTimeout: true}
	if got, want := diagnosticFields(diagDialError(timeout)), "stage=tls reason=tls_dial_timeout"; got != want {
		t.Fatalf("timeout: got %q want %q", got, want)
	}

	unknown := diagDialError(errors.New("sensitive raw detail"))
	if got, want := diagnosticFields(unknown), "stage=tls reason=other_sanitized"; got != want {
		t.Fatalf("unknown dial: got %q want %q", got, want)
	}

	if got, want := diagnosticFields(diagAuth(errors.New("auth: sender nonce mismatch"))), "stage=device_auth reason=auth_nonce_mismatch"; got != want {
		t.Fatalf("auth: got %q want %q", got, want)
	}
	unknownAuth := diagnosticFields(diagAuth(errors.New("sensitive auth detail")))
	if unknownAuth != "stage=device_auth reason=other_sanitized" {
		t.Fatalf("unknown auth: got %q", unknownAuth)
	}
	if strings.Contains(unknownAuth, "sensitive") {
		t.Fatalf("auth diagnostic leaked raw text: %q", unknownAuth)
	}
}

func TestDiagnosticAuthDeviceErrorBounded(t *testing.T) {
	if got, want := diagnosticFields(diagAuth(authDeviceError(7))), "stage=device_auth reason=auth_device_error device_error_type=7"; got != want {
		t.Fatalf("bounded device error: got %q want %q", got, want)
	}
	outOfRange := diagnosticFields(diagAuth(authDeviceError(9999)))
	if !strings.Contains(outOfRange, "device_error_type=other_sanitized") {
		t.Fatalf("out-of-range device error not sanitized: %q", outOfRange)
	}
	if strings.Contains(outOfRange, "9999") {
		t.Fatalf("out-of-range device error leaked number: %q", outOfRange)
	}
}

func TestDiagnosticLaunchReasonWhitelist(t *testing.T) {
	if got, want := diagnosticFields(diagLaunchError(map[string]any{"reason": "APP_UNAVAILABLE"})), "stage=cast launch failed reason=launch_reason_app_unavailable"; got != want {
		t.Fatalf("known launch reason: got %q want %q", got, want)
	}
	unknown := diagnosticFields(diagLaunchError(map[string]any{"reason": "sensitive"}))
	if unknown != "stage=cast launch failed reason=other_sanitized" {
		t.Fatalf("unknown launch reason: got %q", unknown)
	}
	if strings.Contains(unknown, "sensitive") {
		t.Fatalf("launch diagnostic leaked raw text: %q", unknown)
	}
}

func TestDiagnosticAnswerErrorCodeBounded(t *testing.T) {
	known := diagnosticFields(diagAnswerRejected(map[string]any{
		"error": map[string]any{"code": json.Number("42")},
	}))
	if want := "stage=cast answer invalid reason=answer_rejected answer_error_code=42"; known != want {
		t.Fatalf("known answer code: got %q want %q", known, want)
	}

	tooLarge := diagnosticFields(diagAnswerRejected(map[string]any{
		"error": map[string]any{"code": json.Number("100000")},
	}))
	if !strings.Contains(tooLarge, "answer_error_code=other_sanitized") {
		t.Fatalf("large answer code not sanitized: %q", tooLarge)
	}
	if strings.Contains(tooLarge, "100000") {
		t.Fatalf("large answer code leaked number: %q", tooLarge)
	}

	notANumber := diagnosticFields(diagAnswerRejected(map[string]any{
		"error": map[string]any{"code": "sensitive"},
	}))
	if !strings.Contains(notANumber, "answer_error_code=other_sanitized") {
		t.Fatalf("non-numeric answer code not sanitized: %q", notANumber)
	}
}

func TestCloseOnCancelWakesBlockedRead(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var b [1]byte
		_, _ = conn.Read(b[:])
	}()

	client, err := net.Dial("tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	stop := closeOnCancel(ctx, func() { _ = client.Close() })

	readErr := make(chan error, 1)
	go func() {
		var b [1]byte
		_, err := client.Read(b[:])
		readErr <- err
	}()

	cancel()
	select {
	case err := <-readErr:
		if err == nil {
			t.Fatal("blocked read returned nil after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked read was not woken by cancel")
	}
	stop()

	select {
	case <-serverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("peer read did not finish after close")
	}
}

func TestCloseOnCancelStopWithoutCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	called := make(chan struct{})
	stop := closeOnCancel(ctx, func() { close(called) })

	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stop did not return")
	}
	select {
	case <-called:
		t.Fatal("closeFn ran without cancellation")
	default:
	}
}
