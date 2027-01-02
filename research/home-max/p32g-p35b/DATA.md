# Reading the evidence

## Hardware tables

Nine independent connections to one speaker, with 10 ms audio frames at 48 kHz, target 20 ms, early parameter 30 ms and a planned 1.6 s wait after observing readiness. All experiments used Wi-Fi. Times are relative to each run. The target is a protocol setting.

* [markers.csv](markers.csv) contains all 2,061 scheduled markers, including misses. The Mac has 1,203 standard matches and the phone 1,389, with 754 in common. Each marker compares a coded speaker cue with a local reference cue, accounting for their planned separation and path length difference. The Mac reference residual is already removed. Phone channels were checked together. Blank means unavailable or rejected. The separate wide-search Mac column is excluded from regular statistics. Four decimal places preserve calculations and do not express physical accuracy. Medians use each recorder's valid values independently in half-open source-time windows. Missing matches can bias the reported distribution.
* [events.csv](events.csv) contains selected adjacent-frame differences. For each run of at least 130 seconds, select RX gaps ≥35 ms within 0.5 s of 60 s after nominal readiness. Also include all seven injected ramp steps, both cut boundaries and base2 frames 12773–12849. Send gaps use call returns, not wire captures. RTP steps are in ms. RX uses nonduplicate event 14 timestamps in frame order. A negative difference indicates reordering. A missing predecessor leaves the difference blank.
* [detail.csv](detail.csv) gives receiver event times for the base2 incident relative to RX 12773. For each ramp step the origin is the immediately preceding frame's RX. Event 12 value and event 12 timestamp minus RX are distinct. Neither measures speaker output. Missing records cannot establish packet loss.

Order: base1, sr1, sr2, base2, ntp (130 s each), ramp (50 s), cut_cont and cut_jump (22 s each), sustain (300 s). SR RTP offset was +20 ms except on base1, base2 and ntp. Only ntp shifted SR NTP. Ramp added 20 to 80 ms in 10 ms steps, then caught up. The two cuts omitted the same amount of source before frame numbering. No injected cuts in sustain.

## Software tables

Selected controls from 49 P35-A and 38 P35-B runs. All used 10 ms frames and 30 ms early setting. Each row is a run. PCM counts decoded frames. maxgap / maxGap measures the longest decode interval in ms. These are software sink observations only.

* [loopback-a.csv](loopback-a.csv) covers 320-frame runs with target 20 ms. During frames 160–229 feedback was suppressed. Forward packets passed (feedback), were held (hold) or dropped (loss). Floss adds an artificial missing-frame request. A/B continued sending. C/D paused after 21 frames and caught up. E skipped 49 unsent frames. B/D/E applied a 150 ms source-age cutoff to retries. wire counts original transmissions, RX counts distinct reported frames, ret counts retries and rej counts rejected retries.
* [loopback-b.csv](loopback-b.csv) covers 380-frame runs. The first number is target ms. In phase tests 10 loss starts per run at frames 120 + 23j for j = 0…9 alternate one and three dropped frames, reversing order in the second run. ok1/ok3 count fully recovered episodes. stock uses the default player, n adds tracing, z changes the traced processing allowance to zero. nack and tx count requested and retransmitted frames. The delayed pair compares uncapped A against capped B for one late request. Dashes mean inapplicable.

No recordings, absolute timestamps, network addresses, host identities, authentication material or raw logs are included. Offline figures describe these traces only. Prior-stage summaries and session-level counters are reported separately from the calculations supported by these files.
