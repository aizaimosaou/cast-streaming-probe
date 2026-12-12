# Software trials · 2026-12-12

Linux amd64 Go sender to Open Screen dd57df50 dummy receiver over loopback. One fresh receiver process per row. Each trial sent 600 RTP packets. SR counts are sender-side write observations. Checkpoints are parsed Cast feedback events. See [reproduction](../docs/measurement.md).

| Target (ms) | SR mode | SR writes | Checkpoints | Reported range (ms) | Outcome |
|---:|---|---:|---:|---|---|
| 400 | off | 0 | 0 | unavailable | drain timeout |
| 400 | every 500 ms | 24 | 624 | 400–400 | completed |
| 100 | off | 0 | 0 | unavailable | drain timeout |
| 100 | every 500 ms | 24 | 624 | 100–100 | completed |
| 40 | off | 0 | 0 | unavailable | drain timeout |
| 40 | every 500 ms | 24 | 624 | 40–40 | completed |
| 100 | initial only | 1 | 601 | 100–100 | completed |

Each off trial negotiated successfully. The receiver logged drops of packet zero before the first SR. A representative warning with the stream identifier removed follows.

> Dropping packet 0 of frame F0 because it arrived before the first Sender Report.

The same 100 ms on/off outcome occurred from a native Windows x64 build to the Linux receiver over the LAN. Example reports here are from Linux. The Windows run did not count outbound writes independently.

These are single runs per condition. In an earlier exploratory series reusing one receiver and a shorter control deadline, one 100 ms periodic trial lost the control connection after 137 checkpoints. Its cause is unknown. The table uses a fresh receiver and the final 24-second media-phase connection deadline to allow the 12-second stream and 10-second drain to finish. The overall watchdog is 30 seconds.

The initial SR sufficed for this short 100 ms trial. These data cannot resolve long-term drift, speaker compatibility, actual sound timing or why a particular OwnTone installation was out of sync.
