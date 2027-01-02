# Google Home Max acoustic timing

[P35-C field data and P35-D timing analysis](p35c/)

[P32-G through P35-B · Single-speaker interruption tests and software controls](p32g-p35b/)

[P28-P32-F: hardware measurements, queue experiments and offline replay](p28-p32f/README.md) | [Data guide](p28-p32f/DATA.md)

[P27-R1 on a physical Home Max](p27-r1/README.md) · [Sessions](p27-r1/sessions.csv) · [Replay](p27-r1/replay.py)

Six continuous-tone runs advanced the acoustic markers by a median 10.01 ms after 10 ms of compression. In four other runs a mid-session SR offset produced no comparable acoustic shift. All estimates use an uncalibrated local reference.

[Latest measurements and reproduction guide](RESULTS.md) · [P26 session table](p26/sessions.csv) · [Replay script](replay.py)

Across two 240 s runs with the same planned stalls, the median acoustic estimate was 71.53 ms without recovery and 41.68 ms with recovery using known silence. A separate continuous-content run stayed at 70.49 ms. All three use an uncalibrated local reference.

## Earlier evidence (P19–P21)

[Discussion #7410](https://github.com/orgs/music-assistant/discussions/7410) · [P19 repeat and reversal](p19/data/relative.csv) · [P20 fallback](p20/data/relative.csv) · [P21 segment estimates](p21/data/segments.csv) · [P21 marker pairs](p21/data/acoustic.json)

**What accounts for the extra ~66 ms?** Two Home Max speakers were tested individually using native audio-only Cast Streaming (`85CDB22F`) and pre-encoded Opus. Acoustic timing followed changes in the target down to 20 ms. In P21 the median of 14 single-speaker segment residuals was **66.22 ms** (range 61.59–73.59 ms). This estimate includes reference and timing uncertainty. It cannot identify a specific queue, DSP delay, or live Windows capture-to-sound latency.

The repository root still contains the rc4 probe. Each of the P19–P21 folders contains the experimental sender in `src/` and its own data. These are research snapshots for code review. No device access is needed to reproduce the statistics below.

## P19 • Does the result depend on order?

Each sequence used one continuous Mac reference and a fresh Cast session per round. Each round had five pairs. The table uses the 2000 Hz Cast marker time minus the 1300 Hz Mac marker time, measured by envelope cross-correlation in ms.

| Sequence | Targets in order | Median gaps in order |
|---|---|---|
| [A](p19/data/A.txt) | 400, 100, 100, 400 | 327.87, 34.67, 34.90, 333.61 |
| [B](p19/data/B.txt) | 100, 60, 40, 20, 40, 60, 100 | 31.65, −5.30, −21.04, −42.08, −20.74, −4.42, 38.19 |

A1−A2 was +293.20 ms and A3−A4 was −298.71 ms. The symmetric difference was 295.95 ms. The same-target changes were +0.23 ms at 100 and +5.74 ms at 400. The previous 8–12 ms overshoot did not recur. This single sequence cannot separate session variability from the change in reference method. Negative gaps simply mean the Cast sound arrived before the Mac sound.

See [reference scheduling](p19/src/reference_common.go), [sender](p19/src/media.go) and [three estimators](p19/verify_p19.py). The rounded CSV includes all 11 rounds and all three estimators.

## P20 • Why the reference changed

The native helper failed to compile because the SDK headers were unavailable to clang. All eight recorded stages used afplay. [Relative gaps](p20/data/relative.csv) include the reference lead and player startup. Only relative comparisons are meaningful. In one dual session the right-minus-left response to 0/+5/+10/0 ms injection was +0.279/+5.308/+10.302/+0.239 ms. Other sessions had different starting offsets.

The 20 ms stream stopped after 140 s when two consecutive 10 s windows each had at least three late frames. The subsequent drain error obscured the reason. The 40 ms stream ran for 746 s without the same stop policy. Its first and last measured windows were 600 s apart (+13.414 ms). The reference and speaker contributions cannot be separated.

## P21 • Timing model and uncertainty

[Controller](p21/controller.go) · [CoreAudio callback](p21/helper/ref.c) · [Sender reports and events](p21/src/media.go) · [Offline calculation](p21/offline/analyze.py) · [Timeline](p21/data/timeline.json)

| Target (ms) | Main, 20 ms frames | Main, 10 ms frames | Second, 20 ms frames |
|---:|---:|---:|---:|
|20|88.56|84.90|85.49|
|30|91.59|99.72|—|
|40|105.97|103.11|106.98|
|60|125.67|124.14|—|

The main speaker's repeated 20 ms run measured 91.52 ms. Frame duration and target delay are independent. All values above use the decoded media timeline.

A phone recorded both sounds. For a single-speaker pair, let gap be their measured difference in milliseconds. Times present and start are in seconds on the sender clock. The reference pulse starts about 150 ms early. Its center is 5 ms later. For each pulse use the peak sample n_dec measured by continuous local Opus decoding from the first packet, without trimming.

```text
decoded_ms = gap_ms + 1000 * (present + 0.005 - start - n_dec / 48000) - air_ms
```

Use n_in for the source estimate. The reference lead and ~2.5 ms codec lookahead are already accounted for. Do not subtract either again. [Example anchors](p21/assets/single.json) for the first pulse are 96240 and 96361. The measured gap of 241.2054 ms yields a decoded estimate of 88.690 ms.

CoreAudio reported 48 kHz, I/O period 512 frames, device latency 70 frames, stream latency 690 frames, safety offset 74 frames and AU latency 0 s. These values were not blindly summed. Maximum clock mapping residual was 0.009709 ms. That measures clock agreement only. The Mac mic energy trace was all zeros. Physical output timing remains independently uncalibrated and distance differences were unknown (air_ms = 0).

## Longer streams

| Phase | Target (ms) | Seconds | Late frames | Max late (ms) | Decoded median (ms) |
|---|---:|---:|---:|---:|---:|
|P20|20|140|17|44|—|
|P20|40|746|35|86|—|
|P21|20|210|7|32|87.01|
|P21|30|210|4|17|96.47|
|P21|40|630|16|49|113.59|

P21 had 60,600 playback events across 20 formal streams in 17 stages. Preflight runs (`check_*`) are separate. All three main long streams had zero retransmissions. The 20 and 30 ms runs had clusters near 57.7, 117.7 and 177.8 s. The cause remains open. Reported playback events do not timestamp physical output.

## Reproduce from this directory

```sh
python3 p21/offline/report.py p21/data
python3 - <<'PY'
import json, statistics as st
residuals = []
pairs = 0
for s in json.load(open('p21/data/acoustic.json'))['sessions']:
    rows = [r for w in s['windows'] for r in w['raw_pairs']]
    pairs += len(rows)
    if 'decoded_ms' in rows[0]:
        residuals.append(st.median(r['decoded_ms'] for r in rows) - s['delay'])
print(pairs, len(residuals), round(st.median(residuals), 2))  # 462 14 66.22
PY
```

Each segment receives equal weight. Dual-speaker markers are counted separately from the 14 single-speaker estimates. In events.csv, kind 0 denotes playback with signed delay in ms. Match frame numbers to send.csv (lateness in microseconds) and P21 diag.csv. Sender reports retain mono_ns and rtp64. Unix and NTP values are differences from the first report of each stream, so absolute wall-clock alignment is unavailable.

Public data excludes recordings, network traces, addresses, identifiers and raw bundles. P19/P20 acoustic tables are transcribed summaries. P21 includes derived per-pair measurements. Without the recordings one can audit the math and transport logs but cannot independently re-detect the peaks.

## Source and stimuli

Go 1.22+ is required. Run `go test ./...` inside each src directory. The P20/P21 controllers build separately with `go build -o run controller.go` and expect the probe, helper files and assets in the package layout. The original start scripts refer to checksums of the packaged binaries. This tree does not include those executables or serve as a ready-to-run package.

Only generated test signals are included. To regenerate the long Opus stream in a scratch copy of either assets directory, run `python3 build.py` followed by `sha256sum -c SHA256SUMS` on Linux with NumPy, SciPy and libopus.so.0. This rewrites the short stimuli too. Different library versions may produce different bytes. Both original long stream hashes were reproduced locally. Asset generator paths and P19 verification paths were made portable. Offline acoustic analysis additionally requires imageio-ffmpeg for P20/P21 or ffmpeg and ffprobe for P19.

## Questions for reviewers

1. Could the sender's RTP/SR mapping or CoreAudio presentation anchor introduce a common offset? Which measurement would best distinguish it from downstream buffering?
2. Where does ordinary audio mirroring compensate for rendering delay after CastMediaPlayerDefault::OnSyncAudio? In Biggie build 1.56.276060 (Chromium 90.0.4430.225), cast_audio_output_stream.cc, MixerServiceWrapper::GetMaxBufferedFrames uses 50 ms for communication and 70 ms for media. These are buffering targets. We have no proof of runtime occupancy, this route being active, or an exact firmware match to the tested units.
