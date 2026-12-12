package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func buildTestCastFeedback(receiverSSRC, senderSSRC uint32, checkpoint byte, delayMS uint16, padded bool) []byte {
	body := make([]byte, 16)
	binary.BigEndian.PutUint32(body[0:4], receiverSSRC)
	binary.BigEndian.PutUint32(body[4:8], senderSSRC)
	binary.BigEndian.PutUint32(body[8:12], 0x43415354) // "CAST"
	body[12] = checkpoint
	body[13] = 0
	binary.BigEndian.PutUint16(body[14:16], delayMS)

	firstByte := byte(0x80 | 15) // V=2, P=0, FMT=15
	if padded {
		firstByte |= 0x20 // P=1
		body = append(body, 0, 0, 0, 4)
	}

	pkt := make([]byte, 4+len(body))
	pkt[0] = firstByte
	pkt[1] = 206 // PSFB
	binary.BigEndian.PutUint16(pkt[2:4], uint16(len(body)/4))
	copy(pkt[4:], body)
	return pkt
}

func TestMediaParseCompoundPadding(t *testing.T) {
	const (
		senderSSRC   = 1001
		receiverSSRC = 2002
	)
	for _, padded := range []bool{false, true} {
		st := &mediaState{
			lastEnqueued: 50,
			checkpoint:   -1,
			delayFirst:   -1,
			delayLast:    -1,
			delayMin:     -1,
			delayMax:     -1,
			acked:        make(map[int64]bool),
		}
		pkt := buildTestCastFeedback(receiverSSRC, senderSSRC, 10, 40, padded)
		mediaParseCompound(st, pkt, time.Now(), senderSSRC, receiverSSRC, 40)
		if !st.haveCheckpoint || st.checkpoint != 10 || st.checkpointCount != 1 {
			t.Fatalf("padded=%v: unexpected checkpoint state: have=%v ck=%d count=%d",
				padded, st.haveCheckpoint, st.checkpoint, st.checkpointCount)
		}
		if st.delayFirst != 40 || st.delayMin != 40 || st.delayMax != 40 {
			t.Fatalf("padded=%v: unexpected playout delay: first=%d min=%d max=%d",
				padded, st.delayFirst, st.delayMin, st.delayMax)
		}
	}

	// Invalid padding length (0) must be ignored cleanly.
	st := &mediaState{lastEnqueued: 50, checkpoint: -1, delayFirst: -1}
	bad := buildTestCastFeedback(receiverSSRC, senderSSRC, 10, 40, true)
	bad[len(bad)-1] = 0
	mediaParseCompound(st, bad, time.Now(), senderSSRC, receiverSSRC, 40)
	if st.haveCheckpoint || st.checkpointCount != 0 {
		t.Fatalf("expected invalid padding packet to be ignored, got count=%d", st.checkpointCount)
	}
}

func TestMediaBuildSR(t *testing.T) {
	now := time.Unix(1700000000, 500_000_000)
	ntp := mediaNTP(now)
	pkt := mediaBuildSR(12345, ntp, 48000, 50, 4096)
	if len(pkt) != 28 {
		t.Fatalf("unexpected SR length: %d", len(pkt))
	}
	if pkt[0] != 0x80 || pkt[1] != 200 || binary.BigEndian.Uint16(pkt[2:4]) != 6 {
		t.Fatalf("unexpected SR header: %x", pkt[:4])
	}
	if got := binary.BigEndian.Uint32(pkt[4:8]); got != 12345 {
		t.Fatalf("unexpected SSRC: %d", got)
	}
	if got := binary.BigEndian.Uint64(pkt[8:16]); got != ntp {
		t.Fatalf("unexpected NTP: %x != %x", got, ntp)
	}
	if got := binary.BigEndian.Uint32(pkt[16:20]); got != 48000 {
		t.Fatalf("unexpected RTP timestamp: %d", got)
	}
}

func TestAuthenticateSHA256AndSHA1(t *testing.T) {
	now := time.Now()
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Cast Root"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}

	devKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	devTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "Test Cast Device"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	devDER, err := x509.CreateCertificate(rand.Reader, devTmpl, caCert, &devKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}

	tlsKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tlsTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "Temp TLS"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	tlsDER, err := x509.CreateCertificate(rand.Reader, tlsTmpl, tlsTmpl, &tlsKey.PublicKey, tlsKey)
	if err != nil {
		t.Fatal(err)
	}

	rootPEMPath := filepath.Join(t.TempDir(), "root.pem")
	if err := os.WriteFile(rootPEMPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0600); err != nil {
		t.Fatal(err)
	}

	runCase := func(name string, hashAlg uint64, omitHashField bool, devRoot string, wantErr bool) {
		t.Helper()
		serverTLS := tls.Certificate{Certificate: [][]byte{tlsDER}, PrivateKey: tlsKey}
		ln, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{serverTLS}})
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()

		srvErr := make(chan error, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				srvErr <- err
				return
			}
			defer conn.Close()
			p, err := readPacket(conn)
			if err != nil {
				srvErr <- err
				return
			}
			msg, err := authParseDeviceAuthMessage(p.data)
			if err != nil || msg.challenge == nil {
				srvErr <- errors.New("bad challenge")
				return
			}
			signed := append(append([]byte{}, msg.challenge.nonce...), tlsDER...)
			var sig []byte
			if hashAlg == authHashSHA256 {
				d := sha256.Sum256(signed)
				sig, err = rsa.SignPKCS1v15(rand.Reader, devKey, crypto.SHA256, d[:])
			} else {
				d := sha1.Sum(signed)
				sig, err = rsa.SignPKCS1v15(rand.Reader, devKey, crypto.SHA1, d[:])
			}
			if err != nil {
				srvErr <- err
				return
			}
			var resp []byte
			resp = authAppendBytesField(resp, 1, sig)
			resp = authAppendBytesField(resp, 2, devDER)
			resp = authAppendTag(resp, 4, authWireVarint)
			resp = authAppendVarint(resp, authSigPKCS1v15)
			resp = authAppendBytesField(resp, 5, msg.challenge.nonce)
			if !omitHashField {
				resp = authAppendTag(resp, 6, authWireVarint)
				resp = authAppendVarint(resp, hashAlg)
			}
			var reply []byte
			reply = authAppendBytesField(reply, 2, resp)
			srvErr <- writePacket(conn, packet{src: authReceiverID, dst: authSenderID, ns: authNamespace, data: reply, binary: true})
		}()

		client, err := tls.Dial("tcp4", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()

		err = authenticate(client, devRoot)
		if wantErr && err == nil {
			t.Fatalf("%s: expected error, got nil", name)
		}
		if !wantErr && err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		if sErr := <-srvErr; sErr != nil {
			t.Fatalf("%s: server error: %v", name, sErr)
		}
	}

	runCase("sha256", authHashSHA256, false, rootPEMPath, false)
	runCase("sha1-explicit", authHashSHA1, false, rootPEMPath, false)
	runCase("sha1-default-omitted", authHashSHA1, true, rootPEMPath, false)
	runCase("untrusted-production-root", authHashSHA256, false, "", true)
}
