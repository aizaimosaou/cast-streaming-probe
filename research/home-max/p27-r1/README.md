# P27-R1 • Continuous audio and Sender Report timing

One stock Google Home Max, native audio-only Cast Streaming, pre-encoded 48 kHz Opus, 10 ms frames. All 24 measurement sessions used a local CoreAudio reference. The estimates below are relative to that reference. Neither its physical output delay nor the Windows live capture path was calibrated.

[Session ledger](sessions.csv) · [Acoustic pairs](markers.csv) · [Per-frame events](frames.csv.gz) · [Sender Reports](sr.csv) · [Controller actions](control.csv) · [Ping samples](ping.csv)

Run `python3 replay.py` here with Python 3.9+ and no external dependencies. It checks SR offsets, packet and playout counts and marker inclusion. It prints the window medians, event gaps and paired changes from the public data. The separate [earlier P27 experiment](../p27/) simulated a FIFO.

## Continuous audio

At a 15 ms target with 30 ms pre-roll, the sender paused for an extra 54 ms at frame 425. Overlap-add compressed one second of the 330/550 Hz signal starting at 5.2 s into 990 ms. The same compressed asset was used in all three mappings. The 20 s sessions ran in forward and reverse order. Cells show medians in ms over source-time windows [4.5,5.5), [6.5,10) and [16,20). The first window contains markers at 4.5 and 5.0 s.

| Session | After stall | After compression | Final |
|---|---:|---:|---:|
| active_0 (control) | 76.16 | 76.10 | 76.06 |
| continuous_1 | 69.54 | 59.43 | 59.51 |
| mapped_2 | 70.14 | 60.15 | 60.22 |
| jump_3 | 70.46 | 60.41 | 60.43 |
| jump_4 | 74.14 | 64.10 | 64.34 |
| mapped_5 | 70.76 | 60.80 | 60.78 |
| continuous_6 | 71.22 | 61.26 | 61.34 |
| active_7 (control) | 69.69 | 69.62 | unavailable |

The six paired advances were 9.96–10.11 ms (median 10.01). Continuous RTP followed the encoded sample count and the reported playout value V rose by roughly 10 ms. Progressive mapping followed consumed source samples. The jump added 480 ticks at frame 619. Both source-based mappings kept V near 17–18 ms. A separate unstalled jump run moved from 54.76 to 44.75 ms and ended at 45.12 ms. This measures the advance of content against its original schedule. It cannot establish a particular queue depth, perceptual quality or the feasibility of consuming future samples in a live stream.

The depth runs instead skipped one 10 ms silent frame at source index 825. At 10/30 ms pre-roll the changes were 73.58 → 63.61 and 51.03 → 41.02 ms. Matched controls moved by less than 0.1 ms. Pre-roll was varied without measuring internal queue depth.

## Sender Reports

At a 20 ms target, the SR RTP field was advanced by 960 ticks from startup or from the first SR at or after 10 s. The media RTP and NTP timelines were left alone. All sessions lasted 52 s.

| Pre-roll | No offset | Offset from start | Delayed offset, before → after |
|---|---|---|---|
| 0 ms | 82.33 / 84.82 | 73.72 / 75.84 | 89.32 → 89.37 and 84.95 → 85.00 |
| 30 ms | 53.64 | 41.08 | 59.16 → 59.27 and 56.07 → 56.18 |

The first two result columns use whole-session medians. The last compares [1.5,10) and [10,15). With pre-roll V changed near frame 997 from ~12 to ~32 ms in both delayed runs and stayed near 32 through 40 s. The acoustic change seen between startup conditions did not recur when applying the offset during playback. The 41.08 ms result covers 97 accepted pairs in **one** run (40.80–41.36 ms), before the recurring 58.5 s gap.

## Timing and exclusions

The uncorrected 130 s period run had RX event gaps of 58, 49 and 48 ms around frames 5852, 11848 and 11858. Sender intervals were 9.48, 9.62 and 9.89 ms. Median estimates across the three windows were 53.98, 62.37 and 62.54 ms. The 1 Hz ping samples cannot exclude short network or driver stalls.

All 74 retransmissions occurred in active_7. Frames 990 and 992 were sent 20.449 ms apart and RX events were 762 ms apart. Frame 991 lacks a playout report. The last 20 marker pairs failed screening and are excluded. A missing report alone does not establish an audible dropout. Main sessions have 90,190 distinct playout events for 90,191 frames. Two checks add 1,600 frames separately.

## Data and code

- [replay.py](replay.py) uses gap A + reference offset − 2.5 ms from the Opus timing convention. Gap A and B are speaker minus reference peak times in the same recording, using 48 kHz stereo and 24 kHz mono detection with shared coarse cues. The reference offset is the scheduled reference time minus the original source time. A pair requires A and agreement within 0.5 ms. 1,646 of 1,676 passed. Agreement measures detector consistency only.
- Frame times use separate origins. Send times are relative to first send return. RX, decode and playout event times are relative to the first receiver packet event. Feedback arrival and SR monotonic times are relative to sender session start. V is the reported event value in ms. Blank events are missing. Ping times use the session start and each endpoint is identified only by role. The raw recording, network identifiers, full logs and absolute clock origins are withheld.
- [Controller](controller.go) · [sender](src/media.go) · [timing controls](src/p26.go) · [CoreAudio reference](ref.c) · [primary detector](align.py) · [second detector](cross.py). Detector scripts need private recording inputs. The four packaged audio assets are synthetic stimuli. [Overlap-add generator](generate_squeeze.py) uses the sibling P26 generator, NumPy and Linux libopus.
- To build on Apple silicon with Go 1.22+ and Xcode command line tools, run the following in a disposable copy of this directory. The launcher expects a local manifest for the newly built executables. Do not publish generated device logs.

```sh
(cd src && go build -buildvcs=false -o ../probe .)
go build -o run controller.go
shasum -a 256 run probe ref.c assets/*.opuspack > SHA256SUMS
```
