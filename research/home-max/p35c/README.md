# P35-C · Delayed originals and retries on one Home Max

One Mac, one speaker on Wi-Fi, 10 ms audio frames and a 30 ms pre-roll. Each row below is one session. The reported delay is **relative to the Mac speaker reference** after correcting for path length. Absolute source-to-sound latency remains uncalibrated. Do not subtract another 48 ms.

## What arrived late?

| Intervention near 6 s | Mac before (ms) | Mac after (ms) | Change (ms) |
| --- | ---: | ---: | ---: |
| Ignore feedback at the sender for 700 ms, keep sending | 63.49 | 63.53 | +0.04 |
| Omit 70 originals, then send all 70 as retries | 58.57 | 751.96 | +693.39 |
| Hold 70 originals, release them late, zero retries | 59.82 | 731.87 | +672.05 |

These are medians in [1,6) and [8,16) seconds, rounded after subtraction. The two late-delivery runs each have only one accepted phone point in the later window. The feedback-only run has none there. Neither phone series is used to estimate these medians. Ignoring feedback also removed 71 RX/PLAY reports from the log. That count does not measure missing sound.

Delayed originals alone reproduced a large persistent step. Disabling retries alone would not cover that case. The experiment cannot identify which copies reached the speaker during the earlier [P34 interruption](../p32g-p35b/). In the short-loss runs we omitted two isolated frames and two groups of three per session. At both 20 and 100 ms requested delay, all eight drew requests and were retransmitted with RX and PLAY reports. At 20 ms a ninth retry had an original too, so its arriving copy is ambiguous. The earlier software receiver result at 20 ms does not generalize to this speaker. PLAY is a reported handoff event, not proof of glitch-free sound.

## P35-D · Two distinct timing observations

The 300 s unmodified stream had 30,000 first sends and no retries. Frame 24105 has no RX or PLAY report. The following medians use valid markers in the three seconds before and after each frame's nominal source time. See [all gaps of at least 45 ms](expected.txt), including the small changes and missing windows.

| Run and frame | RX gap (ms) | Adjacent send returns (ms) | Mac before → after (ms) | Phone before → after (ms) |
| --- | ---: | ---: | ---: | ---: |
| natural 5833 | 54 | 12.348 | 59.07 → 70.40 | 57.57 → 68.80 |
| sustain 5006 | 104 | 10.062 | 65.87 → 117.71 | 64.06 → 115.93 |
| sustain 5634 | 50 | 10.088 | 117.79 → 117.73 | 116.11 → 116.32 |

Frames 5006–5015 span 89.064 ms in sender returns and 2 ms in receiver timestamps. The largest adjacent send interval for frames 4980–5029 was 13.044 ms. The last 10 s Mac median was 119.21 ms. These observations locate a change between sender returns and receiver reporting. They cannot separate host queuing, Wi-Fi delivery and receiver scheduling. The two recordings support a real acoustic step. The gap alone does not measure the step.

The first near-minute gaps occurred at source times 58.33 and 56.34 s with waits of 1.6 and 3.6 s. Adding the programmed wait gives **59.93 and 59.94 s from controller-observed readiness**. As a cross-check, adding the actual first-send trace time to the planned sender epoch minus the sender's own ready log gives 59.936 and 59.951 s. The epoch is scheduled 30 ms early and the lead is restored after the first 100 frames. These are sender-side reference times, not receiver timer readings. Only one run used the longer wait. This favors a session-related timing hypothesis without identifying a task. The larger step at source 50.06 s preceded the near-minute gap.

## Reproduce

Run `python -B replay.py` here with Python 3.10 or newer, assertions enabled. Compare with [expected.txt](expected.txt). The replay checks source order, sequence continuity, drop and release sets, retry requests and RX coverage. The compact evidence files retain only the result and retry count. The data directory includes preflight. [points.csv](points.csv) retains all 871 formal markers including 810 Mac and 165 phone matches. Blank values are missing or rejected. Timestamps are relative or shifted to a common arbitrary origin. For RX, sum base_ms and delta_ms for kind 2 after removing duplicates. Do not interpret arrival_rel_ns as a speaker clock.

[Recording archives and audio replay](https://github.com/aizaimosaou/cast-streaming-probe/releases/tag/home-max-data-p35c) · [Archive hashes](SHA256SUMS). Use HomeMax-P35C.zip for this run. The launcher reported a Bash 3.2 post-run validation error. The archived diagnostic data passed separate checks on all 46,200 source positions including preflight. No firmware changes or playback fix are claimed.
