# When a Cast interruption changes the sound

**Status · 2027-01-02.** We are waiting for the P35-C field data package from the speaker owner. The latest hardware measurements here are from P34-R2a. P35-A and P35-B are software experiments. Raw recording archives are being held for a later update.

**One Home Max, two recordings, nine connections.** In the five-minute P34 run, relative acoustic delay rose by about 21 ms. In a separate unplanned interruption, new frames appeared before a group of older frames and the sound stayed about 667 ms further behind until the short run ended. These observations cannot establish a physical 60 ms threshold or identify which packet copies arrived.

[Earlier work and code inspection, P32-G to P33-D](NOTES.md) · [Data and methods](DATA.md) · [Previous release](../p28-p32f/)

Run `python3 replay.py` with Python 3.9+ from this directory. It reads only local tables. This reproduces the summaries from extracted measurements. It cannot repeat microphone matching or emulate the speaker.

## P34-R2a · Physical speaker

All values below are milliseconds relative to a local acoustic reference. The Mac and phone heard the same room. The paired traces can corroborate a change but they share the reference. The Mac reference residual was about 47.94 ms. Its input and output contributions are unresolved. Do not subtract it again.

| Test | Observation | Limit |
| --- | --- | --- |
| SR RTP +20 ms in the middle two runs of ABBA | Mac medians at 5–40 s were 61.39, 49.51, 43.49, 66.49. At 63–115 s they were 69.07, 62.57, 66.58, 66.89. | The initial advantage diminished. Four connections, no guaranteed startup gain. |
| SR NTP −20 ms from 10 s | Mac medians 61.27, 61.39, 61.55 across the three windows. | One midstream change. Initial clock mapping remains open. |
| Uninterrupted five-minute run | Mac 50.84 → 62.62 → 71.05 → 71.86. Phone 51.08 → 62.82 → 71.17 → 72.11. | Later event gaps did not keep adding the same delay. |
| Increasing interruptions | Send-return gaps 29–90. RX gaps 29–95. Event 12 values 53–116. | Each step inherited the previous state. No calibrated reserve threshold. |
| Skip 760 ms of unsent source | RTP steps 10 vs 770. Mac medians 110.19 → 35.60 and 84.97 → 36.37. | Both recordings showed a real gap. The starting delays differed. One run each. |

Six long runs had an RX gap of 49–57 ms near source time 58.33–58.35 s. Adding the same planned 1.6 s wait gives about 59.93–59.95 s from observed readiness. Adjacent sender returns were 10.10–11.76 ms apart. Fixed waiting time confounds phase relative to readiness and phase relative to playback. These timestamps do not locate a timer, a network stall or a playback underrun.

### Natural interruption in base2

Send calls continued returning. RX timestamps advanced 713 ms from frame 12774 to 12845. Frames 12845–12847 appeared before the 69 older frames 12776–12844, which occupied just 17 ms of RX time. Frame 12775 has no corresponding RX or playout record. The session logged 70 retries in total. The receiver events identify frames, not individual copies.

The phone marker at 127.5 s measured 67.30 ms. The last four markers at 128–129.5 s had a median of 734.02 ms. A separately flagged wider Mac search found 733.80 ms at 128.5 s. This is a short censored observation. There is no measured time to recovery. A delayed first transmission and a retry can both fit these records.

## P35-A/B · Open Screen software controls

* Blocking feedback alone left 320/320 frames decoded despite only 250 distinct RX reports. Pausing the sender in response created a 502 ms decode gap. Holding first transmissions and releasing them together produced a burst with zero retries.
* Stock single-loss and three-frame recovery counts were 0/10 and 0/10 at 20 ms, 1/10 and 10/10 at 50 ms, and 10/10 and 10/10 at 100 ms. At 20 ms, changing the software processing allowance from 50 to 0 ms restored 40/40 missing frames in the instrumented comparison. The actual speaker allowance is unknown.
* At 400 ms a roughly 210 ms old retry still worked. A blanket 150 ms cutoff lost that frame. A feedback timeout alone is insufficient evidence to discard audio.

These controls show why retransmission count alone cannot diagnose the acoustic step. No sender policy change or receiver firmware identification is implied.

[Discussion and experiment suggestions](https://github.com/music-assistant/support/discussions/7410#discussioncomment-20918225) · [Unsent backlog and NTP](https://github.com/music-assistant/support/discussions/7410#discussioncomment-20884453)
