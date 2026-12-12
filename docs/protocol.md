# What the probe sends

Start with [main.go](../main.go) for CLI options, Cast message framing, the embedded assets and the per-session watchdog. [device.go](../device.go) handles the TLS peer binding and Cast challenge. The two DER files are public trust anchors. Development mode replaces the roots. Never share a development private key.

[session.go](../session.go) connects to the receiver, reads status, launches 85CDB22F, connects to its transport and negotiates a single Opus stream. The optional adaptive extension is off by default. Keep it off for SR comparisons. A launch failure precedes the OFFER. An ANSWER selects streams and a UDP port. It does not confirm an effective acoustic delay.

[media.go](../media.go) encrypts encoded frames with the negotiated key and IV. It sends audio and SR to the negotiated UDP port and handles feedback and retransmissions. See mediaParseCompound, mediaParseReceiverReport and mediaParseCastFeedback. A checkpoint is a feedback event. Multiple reports may refer to the same frame. The reported delay comes from Cast feedback, not the SR or the standard receiver report. No reports means unavailable (−1). RTT uses matched LSR/DLSR and is bounded by the implementation. Ignore rtt_us when rtt_available=0.

## Pulse fixture

The Go build embeds pulse.opuspack. A local Linux machine with Python 3 and libopus.so.0 can regenerate it in an empty directory using the command below from the repository root. Encoder versions can affect the bytes.

```sh
mkdir pulse-check
(cd pulse-check && python3 ../tools/generate.py)
cmp pulse-check/pulse.opuspack pulse.opuspack
```

The generator decodes all 600 frames and verifies ten peaks. The software receiver used in the examples has a dummy player. It does not verify sound output.
