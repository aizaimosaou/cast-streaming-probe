# Notes for OwnTone developers

[Discussion #2087](https://github.com/owntone/owntone-server/issues/2087#issuecomment-7635350511) asks whether missing Sender Reports could explain a synchronization problem. The Go probe is an independent reference. It contains no OwnTone patch.

1. Compare [cast.c at 7d9625b](https://github.com/owntone/owntone-server/blob/7d9625b088e25390da7ecc7e5c0bdfa729afae7a/src/outputs/cast.c) with [media.go](../media.go). The commented sync block near lines 1065–1106 references rtp_sync_packet_next. Check the actual wire format before reusing that helper. Look for PT 200 with the audio SSRC.
2. For an OwnTone experiment, hold its existing app, OFFER, buffering and codec settings fixed. The referenced OFFER includes video and the probe's does not. Comparing the two programs directly would change several variables.
3. After negotiation, try a first SR before the first audio packet for each joining receiver. Map a common reference instant to the matching RTP sample position in the actual stream. Include its RTP origin and account for queued samples exactly once. Do not reset a shared timeline when a new speaker joins.
4. Compare no SR, initial only and periodic SR. Record startup, initial offset against local output and change in offset over several minutes separately. Keep the reference device and its buffering fixed. AirPlay introduces its own latency.
5. If periodic SRs improve long-term alignment, check the behavior again after pause, seek or rejoin. A short successful stream alone cannot establish synchronized playback.

[Open Screen receiver_impl.cc](https://chromium.googlesource.com/openscreen/+/dd57df508f463f65df35ee297564707969e1e789/cast/streaming/impl/receiver_impl.cc#350) drops packet zero of a frame before processing the first SR. In this probe each frame fits in one packet. Physical Cast devices may behave differently. Previous audible playback without SRs is an important reason to keep that distinction.

See [reproduction](measurement.md) and [results](../examples/results.md).
