# Home Max timing experiments, P28–P32-F

How much latency can a sender recover without knowing the receiver's queue depth? We tested this with software players and a single physical Google Home Max. **Sustained absolute latency below 60 ms remains unverified.** The local reference has a combined timing offset we cannot uniquely assign to input and output.

[Previous hardware study](../p27-r1/README.md) · [Discussion](https://github.com/orgs/music-assistant/discussions/7410#discussioncomment-20719727) · [Data guide](DATA.md)

## Reproduce the results

Run in this directory. No speaker, network connection, private recordings or credentials are required.

```sh
python3 replay.py
```

Python 3.10+ with the standard library recomputes timing summaries from extracted measurements. It also summarizes archived simulation rows. It does not re-detect markers from recordings.

For the earlier P32-E drift model, run `python3 drift.py` with NumPy 2.x. The output columns are injected drift, tracking enabled, observations, in-range events, covered events and a vector of FIFO statistics. See [the data guide](DATA.md).

The **experimental P32-F offline sender model** uses Go 1.22+ and the standard library. It is a standalone reconstruction of the timing and PCM processing path. Each run uses about 2 GB of memory and a virtual hour. Run the cases sequentially.

```sh
go build -o simulate simulate.go marks.go ola.go
./simulate -case period_off
./simulate -case period_on
./simulate -case mixed
./simulate -case mixed_attacks
```

This edition generates synthetic samples, processes 10 ms frames, models feedback, schedules repair batches and evaluates a FIFO. The original lab run also encoded Opus. This edition omits the codec, sockets and Cast session setup. It reproduced all four recorded timing summaries, including the twelve individual recovery times. It cannot verify real transport behavior or perceived quality.

## P28 · Same packets, different starting depth

A Windows capture clock released synthetic samples in 160-sample blocks at 48 kHz. Three software players received the same decoded stream. With a requested 30 ms of compression, the median marker advance at the sender was 0.359 ms.

| Software player | Marker advance at consumption |
|---|---:|
| 10 ms initial reserve | 6.349 ms |
| 10 ms initial reserve, consumption paused for 30 ms at 1 s | 30.380 ms |
| 40 ms initial reserve | 30.394 ms |

Three runs per setting. An empty queue has to wait for fresh audio. A player with queued audio can advance content even when the sender has little backlog.

## P29 · One physical Home Max

Pre-generated media, 15 ms requested target, 30 ms pre-roll. After a controlled interruption we compared early and late acoustic markers. Two runs per setting show relative changes, not the absolute DAC latency.

| Requested compression | Measured advance, ms |
|---:|---:|
| 0 ms | 0.045 / 0.014 |
| 10 ms | 9.816 / 9.732 |
| 20 ms | 20.296 / 20.111 |
| 30 ms | 29.527 / 29.771 |

A separate long run had a large interruption. Later markers could be off by a full cycle, so the main paired analysis excludes its tail starting at 109.5 s.

## P30 · Limits of a sender-only estimate

One software arrival trace with an 85 ms gap yielded 44.34, 24.34, 14.34 and 0 ms of extra waiting at starting reserves of 30, 50, 60 and 80 ms. The sender sees identical arrivals. This counterexample explains why a gap alone cannot determine the recovery dose. It does not establish that the speaker implements this FIFO.

## P31 · The reference still matters

In the sustained run, 585 valid markers gave a relative median of **57.78 ms** and P95 of **64.38 ms**. Across sessions, 925 valid pairs from two recording paths agreed to a median absolute difference of 0.091 ms (P95 0.214 ms). Agreement does not calibrate either clock.

Let A include the local speaker's reference bias and short acoustic path, B the microphone timing bias and C the remote output latency. After distance correction, the available observations are A+B, C+B and C−A. The third is the difference of the first two. The median reference residual across 1,724 observations was 47.958 ms. Assigning it all to B would assume A=0. Taking A=5 ms instead moves the sustained median to 62.78 ms while preserving the relative observations.

## P32 · What was predictable?

Across 25 physical sessions from P24–P27, P29 and P31, we anchored each session on the first receiver timestamp gap of at least 35 ms within 500 ms of the first minute after readiness. Two sequences relative to that gap fit **57 of 58** subsequent predicted points within ±10 ms:

- 60,050 × n ms for n = 1, 2, …
- 59,950 + 120,050 × n ms for n = 0, 1, …

A simple 60,000 ms clock matched 3 of 34 later minute marks. The two models predict different numbers of events. This is a retrospective fit. The one miss was 33 ms away in a session with overlapping faults. In P29, varying heartbeat (4,000 to 3,700 ms), Sender Report interval (500 to 431 ms) or start wait (1,400 to 3,130 ms) did not eliminate the pattern. Some gaps had no clear acoustic step. We cannot identify the responsible firmware task or equate every gap with audible silence.

### From estimates to control

- **A/B:** Comparing pre-roll and steady timing gave a session-dependent initial estimate. In 84 scenarios, aggressive initial correction increased modeled underflow in 56. We retained limits on the amount recovered.
- **C/D:** The first gap could be missed when feedback arrived out of order. After pairing by frame number, we compared seven policies over 84 cases each. The guarded fast policy (safe) reduced median recovery in the auto40 replay from 5.939 to 4.123 s. Mean total underflow stayed at 33.053 ms. The recovery metric here differs from F.
- **E:** Under +30 ms/min of synthetic drift, adjusting the prediction from prior observations improved reserve coverage from 41/88 to 88/88. Total modeled underflow stayed at 527 ms in both mixed runs.
- **F:** The controller tracks both sequences, slows or accelerates content progression, and suspends additional compression on stale feedback. It uses only the current 480-sample block and earlier PCM. Attack protection can pause correction for three frames and retrigger. It removes a previous 4 ms lookahead requirement but does not remove intentional buffering. In the original codec experiment, a 4% setting recovered about 72 ms over three seconds on the held-out attack mixture, down from 92 ms with lookahead. Event counts alone cannot establish transparent sound.

### P32-F · Four virtual hours

| Case | Reserve coverage | Cumulative empty time | P95 added delay | Median severe recovery |
|---|---:|---:|---:|---:|
| Periodic only, reserve off | 0/90 | 12 ms | 7 ms | — |
| Periodic only, reserve on | 90/90 | 0 ms | 0 ms | — |
| Mixed faults | 88/88 | 5,168 ms | 20 ms | 21.261 s |
| Mixed faults and frequent attacks | 88/88 | 5,168 ms | 114 ms | 35.821 s |

Coverage measures a controller request, not the actual speaker buffer. The mixed runs deliberately inject six 760 ms interruptions each. Recovery ends when modeled added delay returns to within 7 ms of the initial level. The first attack-heavy version covered 33/88 events and had 102 ms P95 added delay. Preparing earlier improved coverage but raised P95 to 114 ms without reducing total underflow. This remains an experimental tradeoff.

Two questions remain open. What receiver-side activity could produce the two intervals? Which sender-visible measurement can distinguish delayed event reporting from actual downstream queue growth?
