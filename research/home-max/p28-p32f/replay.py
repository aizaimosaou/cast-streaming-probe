import csv
from collections import defaultdict
from pathlib import Path
from statistics import median, mean

root = Path(__file__).parent

def rows(name):
    with (root / (name + '.csv')).open(newline='') as f:
        yield from csv.DictReader(f)

def p95(values):
    v = sorted(values)
    k = (len(v)-1)*0.95
    i = int(k)
    return v[i]+(k-i)*(v[min(i+1, len(v)-1)]-v[i])

markers = defaultdict(list)
for r in rows('p28'):
    offset = int(r['peak_sample']) % 480 / 48 - int(r['marker_ms'])
    markers[r['run'],r['player']].append([int(r[c])/1e6+offset for c in ('send_elapsed_ns','take_elapsed_ns')])
for dose in (0,10,20,30):
    for label in ('low','pause','high'):
        gains = []
        for trial in 'abc':
            tx, take = zip(*markers[trial+str(dose),label])
            gains.append([v[0]-median(v[1:]) for v in (tx,take)])
        print('P28', dose, label, 'send / take', *[round(median(v),3) for v in zip(*gains)])

runs = defaultdict(list)
for r in rows('p29'):
    if r['run'].startswith('fixed'):
        runs[r['run']].append((float(r['source_s']),float(r['relative_ms'])))
for key, points in sorted(runs.items()):
    before = median(y for t,y in points if 4.5 <= t <= 5)
    after = median(y for t,y in points if 10.5 <= t <= 15.5)
    print('P29', key, 'advance', round(before-after, 3))

arrivals = [int(r['rx_elapsed_ns'])/1e6 for r in rows('p30') if r['run']=='750']
for reserve in (10,30,50,60,80,100):
    play = [arrivals[0]+reserve]
    for at in arrivals[1:]:
        play.append(max(at,play[-1]+10))
    print('P30', reserve, 'added wait', round(play[200]-play[174]-260, 2))

mac, diffs = defaultdict(list), []
for r in rows('p31'):
    if r['mac_status']=='ok':
        v = float(r['mac_ms'])
        mac[r['run']].append(v)
        if r['phone_status']=='ok':
            diffs.append(abs(v-float(r['phone_ms'])))
ref = [float(r['residual_ms']) for r in rows('p31-ref')]
print('P31 reference', len(ref), median(ref), 'paired', len(diffs), median(diffs), p95(diffs))
for name,v in mac.items():
    print('P31', name, len(v), 'median / p95', round(median(v),3), round(p95(v),3))

gaps = defaultdict(list)
for r in rows('p32-gaps'):
    gaps[r['phase'],r['run'],int(r['duration_s'])].append((float(r['ready_elapsed_ms']),int(r['rx_elapsed_ms'])))
dual, single, matched = [], [], set()
for (p,n,d), values in gaps.items():
    anchor = next(t for s,t in values if abs(s-60000)<500)
    delta = [t-anchor for s,t in values]
    for minute in range(2,d//60+1):
        single.append(min(abs(t-60000*(minute-1)) for t in delta))
        expected = [60050*(minute-1)]
        if minute%2 == 0:
            expected.append(59950+120050*(minute//2-1))
        for u in expected:
            closest = min(delta,key=lambda t:abs(t-u))
            dual.append(abs(closest-u))
            if abs(closest-u)<=10:
                matched.add((p,n,closest))
print('P32 sessions',len(gaps),'two sequences',len(matched),len(dual),'single',sum(x<=10 for x in single),len(single))
for mode in ('C','safe'):
    cases = [x for x in rows('p32-d') if x['mode']==mode]
    seconds = [float(x['recovery']) for x in cases if x['name']=='auto40' and x['recovery']!='censored']
    print('P32-D', mode, len(cases), 'mean loss / mean p95 / auto40 recovery s',
          mean(float(x['loss']) for x in cases), mean(float(x['p95']) for x in cases), median(seconds))
counts = defaultdict(int)
for r in rows('p32-frames'):
    counts[r['phase'],r['run']] += 1
print('P32-F replay inputs',len(counts),sum(counts.values()))
for r in rows('p32-f'):
    times = [float(x) for x in r['recoveries_s'].split()]
    if times:
        print('P32-F recorded', r['case'], 'median recovery s', median(times))
