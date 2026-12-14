# What the probe sends

Start with [main.go](../main.go) for CLI options, Cast message framing, the embedded assets and the per-session watchdog. [device.go](../device.go) handles the TLS peer binding and Cast challenge. The two DER files are public trust anchors. Development mode replaces the roots. Never share a development private key.

[session.go](../session.go) connects to the receiver, reads status, launches 85CDB22F, connects to its transport and negotiates a single Opus stream. The optional adaptive extension is off by default. Keep it off for SR comparisons. A launch failure precedes the OFFER. An ANSWER selects streams and a UDP port. It does not confirm an effective acoustic delay.

[media.go](../media.go) encrypts encoded frames with the negotiated key and IV. It sends audio and SR to the negotiated UDP port and handles feedback and retransmissions. See mediaParseCompound, mediaParseReceiverReport and mediaParseCastFeedback. A checkpoint is a feedback event. Multiple reports may refer to the same frame. The reported delay comes from Cast feedback, not the SR or the standard receiver report. No reports means unavailable (−1). RTT uses matched LSR/DLSR and is bounded by the implementation. Ignore rtt_us when rtt_available=0.

## Sine fixture

The Go build embeds sine.opuspack. A local Linux machine with Python 3 and libopus.so.0 can regenerate it in an empty directory using the command below from the repository root. Encoder versions can affect the bytes.

```sh
mkdir sine-check
(cd sine-check && python3 ../tools/generate_sine.py)
cmp sine-check/sine.opuspack sine.opuspack
```

The 440 Hz tone lasts 10 seconds with 20 ms fades and one second of silence on each side. The original tools/generate.py generates the pulse sequence used in earlier examples. The software receiver used in the examples has a dummy player. It does not verify sound output.
