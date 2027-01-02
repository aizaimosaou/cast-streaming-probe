# Cast Evidence Notes: P32-G through P33-D

These are historical summaries. The new CSV files cover P34 and selected P35 controls only. See the [earlier traces](../p28-p32f/) for P29/P31.

- **P32-G — Simulation.** A virtual-hour simulation with six 760 ms disruptions reported an median recovery time (excess backlog back within 7 ms of its initial value) changing from 21.261 s to 20.291 s, while cumulative underrun stayed unchanged at 5168 ms.
- **P32-H — Chronological replay.** Replay covered 12 P29/P31 long segments and found 37 gap clusters, of which 34 were scorable. The P32-G error estimate of 2.91 ms used noncausal windows.
- **P32-I — Selective historical replay.** At one second after the trigger, 32 high-confidence clusters had backlog error MAE 1.753 ms and P95 6.083 ms. The two remaining scorable clusters had MAE 16.533 ms. This retrospective split does not validate future online accuracy.
- **P32-J — P31 trace evidence.** In the severe P31 case, 760 ms of source was already skipped as unsent while RTP advanced 10 ms.
- **P32-K — Software experiment.** With 12 losses across 510 frames, 30 ms and 60 ms settings decoded 498 frames, while 100 ms decoded 510.
- **P32-L — Software experiment.** A paced software mix decoded 6094/6094 frames despite a longest decode gap of 1121.1 ms.
- **P32-M — Historical trace analysis.** Across 115 segments, 574,429 sends yielded 574,426 RX/playout pairs. Reordering cannot identify retries.
- **P32-N — Held-out evaluation.** On 21 P25 held-out segments, window median event-wait MAE was 0.357 ms for frames 120–149, measuring protocol timing only.
- **P33-A — Mechanism evidence.** Open Screen read stalls can limit ACKs via the window.
- **P33-B — Static analysis.** In the Biggie 276060 objects inspected, an ACK can precede downstream consumption.
- **P33-C — Code and trace comparison.** Event 12 marks renderer handoff in the inspected path. DAC timing remains unknown. P31 observe30 shows gaps at frames 5831 and 11826 and event lateness of 67 versus 68 ms, while acoustic changes were +15.34 versus +0.03 ms.
- **P33-D — Static analysis.** The two observed uses of GetAudioRenderingDelay were local debug logging and a conditional missing-frame decision. Its 40 ms internal criterion includes frame spacing. No direct report was found in inspected paths.

- **P32-N software loopback.** A 40 ms target with dynamic pacing and a 30 ms target with fixed E=0 each recovered 23/24 injected losses across two traces. Proactive duplicates were enabled. This does not isolate NACK recovery or establish a hardware optimum.

Open Screen reference revision `dd57df508f463f65df35ee297564707969e1e789` (P33-A). Biggie symbols inspected include `OnCompletedFrame`, `LogAudioVideoStatus` and `OnLateAudioFrame`.

**Scope limits.** No claim is made that this is the same live firmware. No reverse burst experiment was run. No source was redistributed.
