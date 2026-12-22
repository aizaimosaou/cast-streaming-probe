package main

// Sanitized failure diagnostics. Every externally visible detail is a token
// from a fixed enum. Unknown causes collapse to other_sanitized; numbers are
// only reported inside a bounded range so receiver-provided text or integers
// are never echoed back.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"syscall"
)

const (
	diagReasonOther = "other_sanitized"

	diagMaxDeviceErrorType = 15
	diagMaxAnswerErrorCode = 999
)

const (
	diagTLSDialTimeout      = "tls_dial_timeout"
	diagTLSDialRefused      = "tls_dial_refused"
	diagTLSHandshakeTimeout = "tls_handshake_timeout"
	diagTLSHandshakeFailed  = "tls_handshake_failed"

	diagRoundTimeout    = "round_timeout_30s"
	diagUserInterrupt   = "user_interrupt"
	diagSessionCanceled = "session_canceled"

	diagAuthNoPeerCert          = "auth_no_peer_cert"
	diagAuthNonceGeneration     = "auth_nonce_generation_failed"
	diagAuthDeadline            = "auth_deadline_failed"
	diagAuthChallengeSend       = "auth_challenge_send_failed"
	diagAuthChallengeRead       = "auth_challenge_read_failed"
	diagAuthUnexpectedReply     = "auth_unexpected_reply"
	diagAuthMalformedReply      = "auth_malformed_reply"
	diagAuthMissingResponse     = "auth_missing_response"
	diagAuthUnsupportedSigAlg   = "auth_unsupported_sig_alg"
	diagAuthUnsupportedHashAlg  = "auth_unsupported_hash_alg"
	diagAuthNonceMismatch       = "auth_nonce_mismatch"
	diagAuthEmptySignature      = "auth_empty_signature"
	diagAuthMissingClientCert   = "auth_missing_client_cert"
	diagAuthTLSCertNotYetValid  = "auth_tls_not_yet_valid"
	diagAuthTLSCertExpired      = "auth_tls_expired"
	diagAuthTLSCertTooLong      = "auth_tls_lifetime_too_long"
	diagAuthInvalidClientCert   = "auth_invalid_client_cert"
	diagAuthInvalidIntermediate = "auth_invalid_intermediate"
	diagAuthChainVerifyFailed   = "auth_chain_verify_failed"
	diagAuthKeyNotRSA           = "auth_key_not_rsa"
	diagAuthSignatureFailed     = "auth_signature_verify_failed"
	diagAuthDevRootReadFailed   = "auth_dev_root_read_failed"
	diagAuthDevRootInvalid      = "auth_dev_root_invalid"
	diagAuthDevRootEmpty        = "auth_dev_root_empty"
	diagAuthNoProductionRoots   = "auth_no_production_roots"
	diagAuthProductionRootBad   = "auth_production_root_invalid"
	diagAuthDeviceError         = "auth_device_error"

	diagConnectWriteFailed = "connect_write_failed"
	diagConnectReadFailed  = "connect_read_failed"
	diagConnectClosed      = "connect_closed"

	diagStatusWriteFailed    = "status_write_failed"
	diagStatusReadFailed     = "status_read_failed"
	diagLaunchWriteFailed    = "launch_write_failed"
	diagLaunchInvalidApp     = "launch_invalid_app"
	diagLaunchInvalidRequest = "launch_invalid_request"
	diagLaunchAppUnavailable = "launch_reason_app_unavailable"
	diagLaunchCancelled      = "launch_reason_cancelled"
	diagLaunchNotFound       = "launch_reason_not_found"
	diagLaunchReasonInvalid  = "launch_reason_invalid_request"
	diagLaunchSystemError    = "launch_reason_system_error"

	diagOfferWriteFailed      = "offer_write_failed"
	diagAnswerReadFailed      = "answer_read_failed"
	diagAnswerBadSequence     = "answer_bad_sequence"
	diagAnswerRejectionReason = "answer_rejected"
	diagAnswerMissing         = "answer_missing"
	diagAnswerBadUDPPort      = "answer_bad_udp_port"
	diagAnswerBadSendIndex    = "answer_bad_send_indexes"
	diagAnswerBadSsrcs        = "answer_bad_ssrcs"
	diagRandomFailed          = "random_failed"

	diagMediaDialFailed      = "media_dial_failed"
	diagMediaInvalidArgument = "media_invalid_argument"
	diagMediaWriteFailed     = "media_write_failed"
	diagMediaReadFailed      = "media_read_failed"
	diagMediaDrainTimeout    = "media_drain_timeout"
	diagMediaLateWindows     = "media_late_windows"
	diagMediaAckGap          = "media_ack_gap"
	diagHeartbeatWriteFailed = "heartbeat_write_failed"
	diagConnectionLost       = "connection_lost"
	diagNoPong               = "no_pong"
)

type diagError struct {
	phase  string
	stage  string
	reason string
	detail string
}

func (e *diagError) Error() string { return e.stage }

func newDiag(stage, reason string) *diagError {
	return &diagError{stage: stage, reason: reason}
}

func stageDiag(stage error, reason string) *diagError {
	return &diagError{stage: stage.Error(), reason: reason}
}

func (e *diagError) field(key string, value any) *diagError {
	e.detail += fmt.Sprintf(" %s=%v", key, value)
	return e
}

// diagnosticFields renders a fixed-token summary. It never includes an error
// string that was not produced by the enum tables above.
func diagnosticFields(err error) string {
	var d *diagError
	if errors.As(err, &d) {
		return "stage=" + d.stage + " reason=" + d.reason + d.detail
	}
	return "stage=other reason=" + diagReasonOther
}

func diagDialError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return newDiag("tls", diagTLSDialTimeout)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return newDiag("tls", diagTLSDialTimeout)
	}
	if errors.Is(err, syscall.ECONNREFUSED) || (runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(10061))) {
		return newDiag("tls", diagTLSDialRefused)
	}
	return newDiag("tls", diagReasonOther)
}

func diagHandshakeError(err error) error {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return newDiag("tls", diagTLSHandshakeTimeout)
	}
	return newDiag("tls", diagTLSHandshakeFailed)
}

func diagAuth(err error) error {
	var d *diagError
	if errors.As(err, &d) {
		return &diagError{stage: "device_auth", reason: d.reason, detail: d.detail}
	}
	if reason, ok := authReason(err.Error()); ok {
		return newDiag("device_auth", reason)
	}
	return newDiag("device_auth", diagReasonOther)
}

func authDeviceError(errType uint64) error {
	d := newDiag("", diagAuthDeviceError)
	if errType <= diagMaxDeviceErrorType {
		d.field("device_error_type", errType)
	} else {
		d.field("device_error_type", diagReasonOther)
	}
	return d
}

var authReasonByMessage = map[string]string{
	"auth: missing TLS peer certificate":           diagAuthNoPeerCert,
	"auth: nonce generation failed":                diagAuthNonceGeneration,
	"auth: failed to set deadline":                 diagAuthDeadline,
	"auth: challenge send failed":                  diagAuthChallengeSend,
	"auth: challenge reply read failed":            diagAuthChallengeRead,
	"auth: unexpected challenge reply":             diagAuthUnexpectedReply,
	"auth: malformed challenge reply":              diagAuthMalformedReply,
	"auth: challenge reply missing response":       diagAuthMissingResponse,
	"auth: unsupported signature algorithm":        diagAuthUnsupportedSigAlg,
	"auth: unsupported hash algorithm":             diagAuthUnsupportedHashAlg,
	"auth: sender nonce mismatch":                  diagAuthNonceMismatch,
	"auth: empty signature":                        diagAuthEmptySignature,
	"auth: missing client certificate":             diagAuthMissingClientCert,
	"auth: TLS certificate not yet valid":          diagAuthTLSCertNotYetValid,
	"auth: TLS certificate expired":                diagAuthTLSCertExpired,
	"auth: TLS certificate lifetime too long":      diagAuthTLSCertTooLong,
	"auth: invalid client certificate":             diagAuthInvalidClientCert,
	"auth: invalid intermediate certificate":       diagAuthInvalidIntermediate,
	"auth: certificate chain verification failed":  diagAuthChainVerifyFailed,
	"auth: client certificate key is not RSA":      diagAuthKeyNotRSA,
	"auth: signature verification failed":          diagAuthSignatureFailed,
	"auth: cannot read developer root":             diagAuthDevRootReadFailed,
	"auth: invalid developer root":                 diagAuthDevRootInvalid,
	"auth: developer root contains no certificate": diagAuthDevRootEmpty,
	"auth: no production roots":                    diagAuthNoProductionRoots,
	"auth: invalid production root":                diagAuthProductionRootBad,
}

func authReason(message string) (string, bool) {
	reason, ok := authReasonByMessage[message]
	return reason, ok
}

var launchReasonByValue = map[string]string{
	"APP_UNAVAILABLE": diagLaunchAppUnavailable,
	"CANCELLED":       diagLaunchCancelled,
	"NOT_FOUND":       diagLaunchNotFound,
	"INVALID_REQUEST": diagLaunchReasonInvalid,
	"SYSTEM_ERROR":    diagLaunchSystemError,
}

func diagLaunchError(obj map[string]any) error {
	reason, ok := launchReasonByValue[sessStr(obj, "reason")]
	if !ok {
		return stageDiag(errSessLaunch, diagReasonOther)
	}
	return stageDiag(errSessLaunch, reason)
}

func diagAnswerRejected(obj map[string]any) error {
	d := stageDiag(errSessInvalid, diagAnswerRejectionReason)
	errorObject, ok := sessMap(obj, "error")
	if !ok {
		return d
	}
	code, ok := sessInt(errorObject, "code")
	if !ok || code < 0 || code > diagMaxAnswerErrorCode {
		return d.field("answer_error_code", diagReasonOther)
	}
	return d.field("answer_error_code", code)
}

func mediaDiag(err error) error {
	switch {
	case errors.Is(err, mediaErrInvalid):
		return stageDiag(err, diagMediaInvalidArgument)
	case errors.Is(err, mediaErrWrite):
		return stageDiag(err, diagMediaWriteFailed)
	case errors.Is(err, mediaErrRead):
		return stageDiag(err, diagMediaReadFailed)
	case errors.Is(err, mediaErrDrain):
		return stageDiag(err, diagMediaDrainTimeout)
	case errors.Is(err, mediaErrLateWindows):
		return stageDiag(err, diagMediaLateWindows)
	case errors.Is(err, mediaErrAckGap):
		return stageDiag(err, diagMediaAckGap)
	default:
		return stageDiag(err, diagReasonOther)
	}
}
