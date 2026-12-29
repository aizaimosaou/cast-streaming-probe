# Home Max timing experiments after P21

[P28-P32-F: hardware measurements, queue experiments and offline replay](p28-p32f/README.md) | [Data guide](p28-p32f/DATA.md)

[P27-R1 on a physical Home Max](p27-r1/README.md) · [Sessions](p27-r1/sessions.csv) · [Replay](p27-r1/replay.py)

Six continuous-tone runs advanced the acoustic markers by a median 10.01 ms after 10 ms of compression. In four other runs a mid-session SR offset produced no comparable acoustic shift. All estimates use an uncalibrated local reference.

[Community report](https://github.com/music-assistant/support/discussions/7410#discussioncomment-20631044) · [Session settings](p26/sessions.csv) · [Recovery decisions](p26/control.csv)

**Can we keep the lower delay after a stall?** In P26, skipping known silence reduced the measured gap by almost exactly the skipped duration. With continuous content, the controller had no such opportunity. Stable sub-60 ms live Windows playback remains unverified.

## Reproduce the statistics

From this directory run `python3 replay.py` with Python 3.9+ and the standard library. It checks marker acceptance, session counts, medians and sender report mappings, then prints P26 comparisons and P27 simulations. The starting point is extracted timing data. Independent peak detection requires the original recordings, which are withheld for privacy along with device identifiers, network details and absolute clock origins.

| Real hardware | Sessions | Frames | Accepted acoustic pairs |
|---|---:|---:|---:|
| [P22](p22/sessions.csv) | 13 | 10,400 | 65 |
| [P24-R1](p24/sessions.csv) | 18 | 54,392 | 190 |
| [P25](p25/sessions.csv) | 21 | 112,792 | 1,694 |
| [P26](p26/sessions.csv) | 12 | 107,972 | 1,119 |
| Total | 64 | 285,556 | 3,068 |

P23 was a separate MaxLab effort. The source snapshots and selected synthetic assets here are for review. They omit the original test bundles. The Python extraction tools in P26 require private inputs. The replay script works independently of those tools.

## How to read the measurements

- Pre-encoded Opus on native Cast Streaming (85CDB22F). In markers.csv, the two acoustic gap estimates must both exist and agree within 0.5 ms. Rejected rows remain visible. Estimate in ms = gap_a_ms + reference_offset_ms − 2.5. The offset relates the local presentation schedule to the planned marker, and 2.5 ms accounts for codec lookahead. The physical Mac output path and propagation distances have no independent calibration. Compare changes within this setup.
- sessions.csv lists target, pre-roll and persistent Sender Report (SR) offsets. Stalls use source frame:duration in ms. For adaptive skips use control.csv. sr.csv contains elapsed sender time and RTP ticks at 48 kHz.
- In frames.csv.gz, compare intervals within a clock. Sender times are in microseconds relative to session-local origins. Receiver events use milliseconds. A reported playout event need not mark physical sound. Positive delay values alone cannot establish audible dropouts.

## What changed

P22 showed variability even at a 5 ms target (74.28 to 92.70 ms). In P24-R1 at a 15 ms target, the two baseline medians were 81.54 and 86.58 ms. With 30 ms pre-roll they were 48.99 and 56.53 ms.

P25 at a 20 ms target gave 88.71 ms initially and 88.44 ms on repeat. Offsetting only the RTP field of every SR by +10/+20/+40 ms gave 83.10/75.05/70.91 ms. Separate 20/40 ms pre-roll runs gave 63.54/51.00 ms. Other settings produced much higher values, including 111.77 ms at target 15 and pre-roll 45. The effect varies by session.

## P26 recovery

At target 15 ms and pre-roll 30 ms, a 54 ms sender stall began at 4.25 s in the dose runs. Skipping 10/20/30/40 ms of silence while advancing RTP reduced the median by 10.16/20.07/29.94/40.00 ms respectively (4.5–8 s versus 8.5–11.5 s). Each dose had one run.

| Session | Duration | Whole-run median | Intervention |
|---|---:|---:|---|
| long_observe | 240 s | 71.53 ms | No recovery |
| long_auto | 240 s | 41.68 ms | 18 ten-ms frames of silence skipped in seven groups |
| active | 180 s | 70.49 ms | 342 checks blocked, no skips |

Both long runs had 54 ms stalls at 4.25, 73.25 and 154.25 s. The active run only had the first two. In long_auto from 9.5 s onward, all 163 accepted direct pairs were below 60 ms (median 40.56, P95 44.44 ms). [Denser sampling](p26/interpolated.csv) using interpolated reference timing found 431/433 below 60 ms (median 41.62, P95 44.25 ms). These sets overlap. The direct pairs alone miss excursions.

Receiver event gaps of about 55–59 ms recur near 58.5, 118.5, 178.6 and 238.6 s in long_auto despite regular sender spacing. The cause remains open. The controller's mean absolute prediction error was 1.08 ms in blind but 13.29 ms with both SR offset and pre-roll at 20 ms. Its estimate does not generalize across all mappings.

## P27 software simulation (before P27-R1)

[Run ledger](p27/runs.csv) · [Timing traces](p27/frames.csv.gz) · [Tone check](p27/tone.txt)

The replay models a FIFO starting at the seventh decoded frame with ten initial phases, consuming one frame every 10 ms. It compares median offsets in frame ranges [450,500) and [850,1150). Compressing 300 frames into 297 moves the source timeline by 30 ms by construction. A simulated reduction demonstrates consistency with this model. The separate [P27-R1 hardware study](p27-r1/) measures acoustic timing. Perceptual quality remains untested.

The ledger retains failed attempts separately. Three software drain timeouts ended at 17, 1,057 and 1,175 decoded frames. Two follow-up runs near sequence wrap and four traced runs completed. The cause of the interruptions remains unresolved.
