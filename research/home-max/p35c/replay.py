"""Offline replay of relative timing. Python 3.10+, standard library."""
import csv
from pathlib import Path
from statistics import median
from trace35 import audit

root = Path(__file__).resolve().parent
def rows(p):
    with p.open(encoding="utf-8-sig") as stream:
        return list(csv.DictReader(stream))

def timing(n, i, tx, rx, ready, points):
    t = i / 100
    gap = rx[i] - rx[i-1]
    send = (tx[i] - tx[i-1]) / 1e6
    print(f"{n} frame {i} RX {gap} ms, send {send:.3f} ms, "
          f"scheduled since observed ready {ready+t:.2f} s")
    for key in ["mac","phone"]:
        seq = points[key]
        def window(lo, hi):
            a = [v for s,v in seq if lo <= s < hi]
            return f"{median(a):.2f} ({len(a)})" if a else "NA"
        print(key, window(t-3,t), "->", window(t,t+3))

if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run with assertions enabled")
    import json
    data = root / "data"
    stages = {p["name"]:p for p in json.loads((data/"timeline.json").read_text())}
    evidence = audit(data)
    marks = rows(root/"points.csv")
    for n,p in stages.items():
        e = evidence[n]
        print(n, e["rx"], e["play"], e["actions"].get("retry",0), "RX, PLAY, retries")
        points = {k:[(float(x["t_s"]),float(x[k])) for x in marks if x["part"]==n and x[k]] for k in ["mac","phone"]}
        print("valid", *(len(v) for v in points.values()))
        if n in ["back","loss","hold"]:
            for k,seq in points.items():
                for lo,hi in [(1,6),(8,16)]:
                    a = [v for s,v in seq if lo<=s<hi]
                    print(k,lo,hi,len(a),round(median(a),3) if a else "NA")
        if n not in ["natural","sustain"]:
            continue
        tx = [int(r["send_return_ns"]) for r in rows(data/n/"send.csv")]
        rx = {int(x["frame"]):int(x["base_ms"])+int(x["delta_ms"]) for x in rows(data/n/"events.csv")
              if x["kind"]=="2" and x["duplicate"]=="false"}
        for i in sorted(rx):
            if i-1 in rx and rx[i]-rx[i-1]>=45:
                timing(n,i,tx,rx,p["start"]-p["ready_observed"],points)
        if n=="sustain":
            print("5006-5015 RX span ms",rx[5015]-rx[5006],"send span ms",round((tx[5015]-tx[5006])/1e6,3))
            print("local max send gap ms",max(tx[i]-tx[i-1] for i in range(4980,5030))/1e6)
            print("last 10s Mac",round(median(v for s,v in points["mac"] if 290<=s<300),3))
