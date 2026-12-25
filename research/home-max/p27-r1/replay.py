import csv
import gzip
import statistics as st
from collections import defaultdict
from pathlib import Path

root = Path(__file__).resolve().parent
sessions = list(csv.DictReader((root / 'sessions.csv').open()))
markers = defaultdict(dict)
errors = []
total = 0
for m in csv.DictReader((root / 'markers.csv').open()):
    total += 1
    ok = bool(m['gapA_ms']) and abs(float(m['gapA_ms']) - float(m['gapB_ms'])) <= .5
    assert int(ok) == int(m['accepted'])
    if ok:
        errors.append(abs(float(m['gapA_ms']) - float(m['gapB_ms'])))
        markers[m['session']][float(m['t_s'])] = round(float(m['gapA_ms']) + float(m['ref_offset_ms']) - 2.5, 5)
print('accepted / scheduled, detector difference median and p95 (ms)', len(errors), total,
      round(st.median(errors), 4), round(st.quantiles(errors, n=100)[94], 4))
frames = defaultdict(list)
with gzip.open(root / 'frames.csv.gz', 'rt') as f:
    for r in csv.DictReader(f):
        frames[r['session']].append(r)
for r in csv.DictReader((root / 'sr.csv').open()):
    ns = int(r['mono_ns'])
    n = r['session']
    shift = int(r['rtp']) - ns * 48000 // 10**9
    assert shift == int(r['offset_ticks'])
    assert shift == (960 if n.startswith('fixed') or (n.startswith('delayed') and ns >= 10**10) else 0)
drops = []
print('session, accepted, overall median, window medians, V medians (ms)')
for p in sessions:
    n = p['session']
    f = frames[n]
    assert len(f) == int(p['packets'])
    assert sum(bool(r['play_rel_ms']) for r in f) == int(p['play'])
    if p['phase'] == 'check':
        continue
    v = markers[n]
    duration = int(p['duration_s'])
    windows = {20: [(1.5,4.25),(4.5,5.5),(6.5,10),(16,20)],
               18: [(1.5,8.25),(8.5,12),(12,18)],
               52: [(1.5,10),(10,15),(35,45),(45,52)],
               130: [(1.5,58.5),(58.5,118.5),(118.5,130)]}[duration]
    estimates = []
    feedback = []
    for lo, hi in windows:
        x = [y for t,y in v.items() if lo <= t < hi]
        estimates.append(st.median(x) if x else None)
        feedback.append(st.median(int(r['V_ms']) for r in f[int(lo*100):int(hi*100)] if r['V_ms']))
    print(n, len(v), round(st.median(v.values()),2),
          [round(x,2) if x is not None else None for x in estimates], feedback)
    if p['kind'] == 'squeeze' and p['stalls']:
        drops.append(estimates[1]-estimates[2])
    if n.startswith('delayed_e30'):
        print('V at frames 994-1000', [r['V_ms'] for r in f[994:1001]])
    if n in ('period','active_7'):
        prev = None
        for r in f[200:]:
            if not r['rx_rel_ms']:
                continue
            if prev:
                gap = int(r['rx_rel_ms']) - int(prev['rx_rel_ms'])
                if gap >= 45:
                    print('frames, RX gap, send interval (ms)', prev['frame'], r['frame'], gap,
                          round((int(r['send_rel_ns'])-int(prev['send_rel_ns']))/1e6,3))
            prev = r
print('compression n, min/median/max (ms)',len(drops),*[round(x(drops),2) for x in (min,st.median,max)])
print('main packets, play events, retransmits',*[sum(int(p[k]) for p in sessions if p['phase']=='main')
      for k in ('packets','play','retransmits')])
