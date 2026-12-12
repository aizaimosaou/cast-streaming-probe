# Sender clock

The first RTP timestamp is zero. Frame n is scheduled at start + n × 20 ms and carries timestamp n × 960 modulo 2^32. A retransmission keeps the frame timestamp.

In [media.go](../media.go), stream takes a start sample before the first packet. sendSR uses one time sample for both clocks. mediaNTP converts Unix wall time to NTP seconds (Unix + 2208988800) and a 32-bit fractional second. The RTP field is floor(monotonic elapsed seconds × 48000), modulo 2^32. At exactly 500 ms it would be 24000. A delayed wake-up changes this value. A system clock step can disturb the mapping.

mediaBuildSR emits a 28-byte RTCP PT 200 packet in network byte order. Offsets 4, 8, 16, 20 and 24 hold SSRC, NTP, RTP, packet count and octet count. Counts start at zero. The probe counts audio payload bytes excluding Cast headers. Check payload accounting before porting to another packetizer.

The first SR precedes the first RTP write. Later SRs are scheduled on the media loop, skipping missed deadlines. UDP arrival order is not guaranteed. The default interval is 500 ms. The CLI accepts 20–30000 ms. An interval of 30000 ms leaves only the initial SR during this short trial. With SR disabled the interval field is inactive.

These samples describe a synthetic timeline. A continuous player has to account for its own sample position, queue depth, pauses and clock discipline. This tool does not implement a drift control loop.
