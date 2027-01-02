"""Calculate relative timing summaries from the public, de-identified tables."""
import csv
from pathlib import Path
from statistics import median


def read(filename):
    with Path(__file__).with_name(filename).open(encoding="utf-8", newline="") as f:
        return list(csv.DictReader(f))


marks = read("markers.csv")
events = read("events.csv")
detail = read("detail.csv")
assert len(marks) == len({(r["part"], float(r["t_s"])) for r in marks}) == 2061
assert sum(bool(r["mac_ms"] and r["phone_ms"]) for r in marks) == 754


def window(part, start, end):
    rows = [r for r in marks if r["part"] == part and start <= float(r["t_s"]) < end]
    result = []
    for key in ("mac_ms", "phone_ms"):
        values = [float(r[key]) for r in rows if r[key]]
        result.append(median(values) if values else None)
        result.append(len(values))
    return result


print("Source window [start,end) seconds | Mac ms, count | phone ms, count")
for run in ("base1", "sr1", "sr2", "base2", "sustain", "ntp", "cut_cont", "cut_jump"):
    intervals = [(5, 40), (63, 115)]
    if run == "sustain":
        intervals += [(124, 175), (240, 300)]
    elif run == "ntp":
        intervals = [(1.5, 10), (11, 40), (40, 55)]
    elif run.startswith("cut"):
        intervals = [(1.5, 6.68), (7.44, 22)]
    for left, right in intervals:
        m, n, p, q = window(run, left, right)
        print(run, left, right, round(m, 3), n, round(p, 3), q)

near = [r for r in events if 57.9 < float(r["source_s"]) < 58.9]
steps = [r for r in events if r["part"] == "ramp"]
cuts = [r for r in events if r["part"].startswith("cut")]
assert (len(near), len(steps), len(cuts)) == (6, 7, 2)
for r in near:
    print("Ready phase s / send / RX ms", r["part"], round(float(r["source_s"]) + 1.6, 2),
          r["send_gap_ms"], r["rx_gap_ms"])
for r in cuts:
    print(r["part"], "send / RTP ms", r["send_gap_ms"], r["rtp_step_ms"])
print("Ramp send / RX / event 12 value | change in Mac / phone medians (3 s each side)")
play = {r["frame"]: r["play_value_ms"] for r in detail if r["part"] == "ramp"}
for r in steps:
    t = float(r["source_s"])
    a, b = window("ramp", t - 3, t), window("ramp", t, t + 3)
    print(r["send_gap_ms"], r["rx_gap_ms"], play[r["frame"]],
          *(round(b[i] - a[i], 2) for i in (0, 2)))

rx = {int(r["frame"]): int(r["rx_rel_ms"]) for r in detail
      if r["part"] == "base2" and r["rx_rel_ms"]}
old = [rx[j] for j in range(12776, 12845)]
assert max(rx[j] for j in range(12845, 12848)) < min(old)
print("base2 RX gap ms, older frames, span ms", rx[12845] - rx[12774], len(old), max(old) - min(old))
before = window("base2", 127.5, 128)
after = window("base2", 128, 130)
assert (before[3], after[3]) == (1, 4)
print("Phone step ms", round(after[2] - before[2], 4))
print("Separate Mac wide matches", [(r["t_s"], r["mac_wide_ms"]) for r in marks if r["mac_wide_ms"]])

a = {r["case"]: r for r in read("loopback-a.csv")}
for case in ("feedbackA", "feedbackC", "holdA", "lossA", "FlossA"):
    print(case, "RX, decoded, retries, max gap ms", *(a[case][k] for k in ("RX", "PCM", "ret", "maxgap")))
b = read("loopback-b.csv")
for mode in ("stock_20", "stock_50", "stock_100", "n_20", "z_20"):
    rows = [r for r in b if r["id"].startswith(mode + "_")]
    assert len(rows) == 2
    print(mode, "single / triple recovered out of 10 each, PCM out of 760",
          *(sum(int(r[k]) for r in rows) for k in ("ok1", "ok3", "PCM")))
print("Late request, uncapped / capped PCM", *(r["PCM"] for r in b if "delayed" in r["id"]))
