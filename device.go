package main

// DeviceAuth for the Cast V2 control plane. The sender sends an
// AuthChallenge with a random nonce; the receiver replies with a certificate
// chain and an RSASSA-PKCS1-v1.5 signature (SHA-256 requested; SHA-1 also
// accepted for legacy Cast receivers, matching Open Screen's default policy)
// over (sender_nonce || TLS leaf certificate DER). The chain must terminate in
// the production Cast roots, or in the developer root when one is supplied.
//
// Revocation is not checked: the protocol's default CRL policy is optional and
// this probe has no CRL trust anchor.

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	authNamespace  = "urn:x-cast:com.google.cast.tp.deviceauth"
	authSenderID   = "sender-0"
	authReceiverID = "receiver-0"

	authNonceSize          = 16
	authTimeout            = 10 * time.Second
	authMaxTLSCertLifetime = 4 * 24 * time.Hour

	authSigUnspecified = 0
	authSigPKCS1v15    = 1

	authHashSHA1   = 0
	authHashSHA256 = 1

	authWireVarint  = 0
	authWireFixed64 = 1
	authWireBytes   = 2
	authWireFixed32 = 5
)

var authAudioOnlyPolicyOID = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 5, 2}

type authChallenge struct {
	sigAlg  uint64
	nonce   []byte
	hashAlg uint64
}

type authResponse struct {
	signature     []byte
	clientCert    []byte
	intermediates [][]byte
	sigAlg        uint64
	nonce         []byte
	hashAlg       uint64
}

type authDeviceAuthMessage struct {
	challenge *authChallenge
	response  *authResponse
	errType   uint64
	hasError  bool
}

func authenticate(c *tls.Conn, devRoot string) error {
	state := c.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return errors.New("auth: missing TLS peer certificate")
	}
	tlsLeaf := state.PeerCertificates[0]

	roots, err := authRootPool(devRoot)
	if err != nil {
		return err
	}

	nonce := make([]byte, authNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return errors.New("auth: nonce generation failed")
	}

	if err := c.SetDeadline(time.Now().Add(authTimeout)); err != nil {
		return errors.New("auth: failed to set deadline")
	}
	defer c.SetDeadline(time.Time{})

	if err := writePacket(c, packet{
		src:    authSenderID,
		dst:    authReceiverID,
		ns:     authNamespace,
		data:   authMarshalChallenge(nonce),
		binary: true,
	}); err != nil {
		return errors.New("auth: challenge send failed")
	}

	reply, err := readPacket(c)
	if err != nil {
		return errors.New("auth: challenge reply read failed")
	}
	if reply.ns != authNamespace || !reply.binary {
		return errors.New("auth: unexpected challenge reply")
	}

	message, err := authParseDeviceAuthMessage(reply.data)
	if err != nil {
		return errors.New("auth: malformed challenge reply")
	}
	if message.hasError {
		return fmt.Errorf("auth: device reported error type %d", message.errType)
	}
	if message.challenge != nil || message.response == nil {
		return errors.New("auth: challenge reply missing response")
	}
	response := message.response

	if response.sigAlg != authSigPKCS1v15 && response.sigAlg != authSigUnspecified {
		return errors.New("auth: unsupported signature algorithm")
	}
	if response.hashAlg != authHashSHA256 && response.hashAlg != authHashSHA1 {
		return errors.New("auth: unsupported hash algorithm")
	}
	if len(response.nonce) != len(nonce) ||
		subtle.ConstantTimeCompare(response.nonce, nonce) != 1 {
		return errors.New("auth: sender nonce mismatch")
	}
	if len(response.signature) == 0 {
		return errors.New("auth: empty signature")
	}
	if len(response.clientCert) == 0 {
		return errors.New("auth: missing client certificate")
	}

	now := time.Now()
	if err := authVerifyTLSCertificateValidity(tlsLeaf, now); err != nil {
		return err
	}

	leaf, err := x509.ParseCertificate(response.clientCert)
	if err != nil {
		return errors.New("auth: invalid client certificate")
	}
	intermediates := x509.NewCertPool()
	for _, der := range response.intermediates {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return errors.New("auth: invalid intermediate certificate")
		}
		intermediates.AddCert(cert)
	}

	chains, err := leaf.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
		CurrentTime:   now,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil || len(chains) == 0 || len(chains[0]) == 0 {
		return errors.New("auth: certificate chain verification failed")
	}

	publicKey, ok := leaf.PublicKey.(*rsa.PublicKey)
	if !ok {
		return errors.New("auth: client certificate key is not RSA")
	}
	signed := make([]byte, 0, len(response.nonce)+len(tlsLeaf.Raw))
	signed = append(signed, response.nonce...)
	signed = append(signed, tlsLeaf.Raw...)
	hashName := "sha256"
	switch response.hashAlg {
	case authHashSHA256:
		digest := sha256.Sum256(signed)
		if err := rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], response.signature); err != nil {
			return errors.New("auth: signature verification failed")
		}
	case authHashSHA1:
		hashName = "sha1"
		digest := sha1.Sum(signed)
		if err := rsa.VerifyPKCS1v15(publicKey, crypto.SHA1, digest[:], response.signature); err != nil {
			return errors.New("auth: signature verification failed")
		}
	default:
		return errors.New("auth: unsupported hash algorithm")
	}

	policy := "unrestricted"
	for _, cert := range chains[0] {
		if authHasAudioOnlyPolicy(cert) {
			policy = "audio_only"
			break
		}
	}
	trust := "production"
	if devRoot != "" {
		trust = "developer"
	}
	evidence("device_auth", "result=ok trust=%s policy=%s hash=%s chain=%d",
		trust, policy, hashName, len(chains[0]))
	return nil
}

func authVerifyTLSCertificateValidity(cert *x509.Certificate, now time.Time) error {
	if now.Before(cert.NotBefore) {
		return errors.New("auth: TLS certificate not yet valid")
	}
	if now.After(cert.NotAfter) {
		return errors.New("auth: TLS certificate expired")
	}
	if cert.NotAfter.After(now.Add(authMaxTLSCertLifetime)) {
		return errors.New("auth: TLS certificate lifetime too long")
	}
	return nil
}

func authHasAudioOnlyPolicy(cert *x509.Certificate) bool {
	for _, oid := range cert.PolicyIdentifiers {
		if oid.Equal(authAudioOnlyPolicyOID) {
			return true
		}
	}
	return false
}

func authRootPool(devRoot string) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if devRoot != "" {
		data, err := os.ReadFile(devRoot)
		if err != nil {
			return nil, errors.New("auth: cannot read developer root")
		}
		count := 0
		for len(data) > 0 {
			block, rest := pem.Decode(data)
			if block == nil {
				break
			}
			data = rest
			if block.Type != "CERTIFICATE" {
				continue
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, errors.New("auth: invalid developer root")
			}
			pool.AddCert(cert)
			count++
		}
		if count == 0 {
			return nil, errors.New("auth: developer root contains no certificate")
		}
		return pool, nil
	}

	if len(castRoots) == 0 {
		return nil, errors.New("auth: no production roots")
	}
	for _, der := range castRoots {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, errors.New("auth: invalid production root")
		}
		pool.AddCert(cert)
	}
	return pool, nil
}

func authMarshalChallenge(nonce []byte) []byte {
	var challenge []byte
	challenge = authAppendBytesField(challenge, 2, nonce)
	challenge = authAppendTag(challenge, 3, authWireVarint)
	challenge = authAppendVarint(challenge, authHashSHA256)

	var message []byte
	message = authAppendBytesField(message, 1, challenge)
	return message
}

func authParseDeviceAuthMessage(data []byte) (*authDeviceAuthMessage, error) {
	message := &authDeviceAuthMessage{}
	offset := 0
	for offset < len(data) {
		field, wire, err := authReadTag(data, &offset)
		if err != nil {
			return nil, err
		}
		switch field {
		case 1:
			if wire != authWireBytes {
				return nil, errors.New("auth: invalid challenge field")
			}
			value, err := authReadBytes(data, &offset)
			if err != nil {
				return nil, err
			}
			challenge := &authChallenge{}
			if err := authParseChallenge(value, challenge); err != nil {
				return nil, err
			}
			message.challenge = challenge
		case 2:
			if wire != authWireBytes {
				return nil, errors.New("auth: invalid response field")
			}
			value, err := authReadBytes(data, &offset)
			if err != nil {
				return nil, err
			}
			if message.response == nil {
				message.response = &authResponse{sigAlg: authSigPKCS1v15}
			}
			if err := authParseResponse(value, message.response); err != nil {
				return nil, err
			}
		case 3:
			if wire != authWireBytes {
				return nil, errors.New("auth: invalid error field")
			}
			value, err := authReadBytes(data, &offset)
			if err != nil {
				return nil, err
			}
			if err := authParseError(value, message); err != nil {
				return nil, err
			}
		default:
			if err := authSkipField(data, &offset, wire); err != nil {
				return nil, err
			}
		}
	}
	return message, nil
}

func authParseChallenge(data []byte, challenge *authChallenge) error {
	offset := 0
	for offset < len(data) {
		field, wire, err := authReadTag(data, &offset)
		if err != nil {
			return err
		}
		switch field {
		case 1:
			if wire != authWireVarint {
				return errors.New("auth: invalid challenge signature field")
			}
			challenge.sigAlg, err = authReadVarint(data, &offset)
		case 2:
			if wire != authWireBytes {
				return errors.New("auth: invalid challenge nonce field")
			}
			challenge.nonce, err = authReadBytes(data, &offset)
		case 3:
			if wire != authWireVarint {
				return errors.New("auth: invalid challenge hash field")
			}
			challenge.hashAlg, err = authReadVarint(data, &offset)
		default:
			err = authSkipField(data, &offset, wire)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func authParseResponse(data []byte, response *authResponse) error {
	offset := 0
	for offset < len(data) {
		field, wire, err := authReadTag(data, &offset)
		if err != nil {
			return err
		}
		switch field {
		case 1:
			if wire != authWireBytes {
				return errors.New("auth: invalid response signature field")
			}
			response.signature, err = authReadBytes(data, &offset)
		case 2:
			if wire != authWireBytes {
				return errors.New("auth: invalid response certificate field")
			}
			response.clientCert, err = authReadBytes(data, &offset)
		case 3:
			if wire != authWireBytes {
				return errors.New("auth: invalid response intermediate field")
			}
			var value []byte
			value, err = authReadBytes(data, &offset)
			if err == nil {
				response.intermediates = append(response.intermediates, value)
			}
		case 4:
			if wire != authWireVarint {
				return errors.New("auth: invalid response signature algorithm field")
			}
			response.sigAlg, err = authReadVarint(data, &offset)
		case 5:
			if wire != authWireBytes {
				return errors.New("auth: invalid response nonce field")
			}
			response.nonce, err = authReadBytes(data, &offset)
		case 6:
			if wire != authWireVarint {
				return errors.New("auth: invalid response hash algorithm field")
			}
			response.hashAlg, err = authReadVarint(data, &offset)
		case 7:
			// CRL: accepted but not checked (see the note at the top).
			if wire != authWireBytes {
				return errors.New("auth: invalid response CRL field")
			}
			_, err = authReadBytes(data, &offset)
		default:
			err = authSkipField(data, &offset, wire)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func authParseError(data []byte, message *authDeviceAuthMessage) error {
	offset := 0
	for offset < len(data) {
		field, wire, err := authReadTag(data, &offset)
		if err != nil {
			return err
		}
		if field == 1 {
			if wire != authWireVarint {
				return errors.New("auth: invalid error type field")
			}
			message.errType, err = authReadVarint(data, &offset)
			if err != nil {
				return err
			}
			message.hasError = true
			continue
		}
		if err := authSkipField(data, &offset, wire); err != nil {
			return err
		}
	}
	return nil
}

func authAppendTag(dst []byte, field, wire int) []byte {
	return authAppendVarint(dst, uint64(field)<<3|uint64(wire))
}

func authAppendVarint(dst []byte, value uint64) []byte {
	for value >= 0x80 {
		dst = append(dst, byte(value)|0x80)
		value >>= 7
	}
	return append(dst, byte(value))
}

func authAppendBytesField(dst []byte, field int, value []byte) []byte {
	dst = authAppendTag(dst, field, authWireBytes)
	dst = authAppendVarint(dst, uint64(len(value)))
	return append(dst, value...)
}

func authReadTag(data []byte, offset *int) (int, int, error) {
	value, err := authReadVarint(data, offset)
	if err != nil {
		return 0, 0, err
	}
	field := value >> 3
	wire := int(value & 7)
	if field == 0 || field > (1<<29)-1 {
		return 0, 0, errors.New("auth: invalid protobuf field")
	}
	switch wire {
	case authWireVarint, authWireFixed64, authWireBytes, authWireFixed32:
	default:
		return 0, 0, errors.New("auth: invalid protobuf wire type")
	}
	return int(field), wire, nil
}

func authReadVarint(data []byte, offset *int) (uint64, error) {
	var value uint64
	for index := 0; index < 10; index++ {
		if *offset >= len(data) {
			return 0, errors.New("auth: truncated varint")
		}
		b := data[*offset]
		*offset++
		if index == 9 && b > 1 {
			return 0, errors.New("auth: varint overflow")
		}
		value |= uint64(b&0x7f) << (7 * uint(index))
		if b < 0x80 {
			return value, nil
		}
	}
	return 0, errors.New("auth: varint overflow")
}

func authReadBytes(data []byte, offset *int) ([]byte, error) {
	length, err := authReadVarint(data, offset)
	if err != nil {
		return nil, err
	}
	if length > uint64(len(data)-*offset) {
		return nil, errors.New("auth: truncated bytes field")
	}
	start := *offset
	*offset += int(length)
	return data[start:*offset], nil
}

func authSkipField(data []byte, offset *int, wire int) error {
	switch wire {
	case authWireVarint:
		_, err := authReadVarint(data, offset)
		return err
	case authWireFixed64:
		if len(data)-*offset < 8 {
			return errors.New("auth: truncated fixed64 field")
		}
		*offset += 8
	case authWireBytes:
		_, err := authReadBytes(data, offset)
		return err
	case authWireFixed32:
		if len(data)-*offset < 4 {
			return errors.New("auth: truncated fixed32 field")
		}
		*offset += 4
	default:
		return errors.New("auth: invalid protobuf wire type")
	}
	return nil
}
