"""Recompute the published summaries from relative timing data (Python 3.9+)."""
import csv
import gzip
from collections import defaultdict
from pathlib import Path
from statistics import mean, median, quantiles

root = Path(__file__).resolve().parent


def rows(path):
    with (gzip.open(path, 'rt') if path.suffix == '.gz' else path.open()) as f:
        yield from csv.DictReader(f)


def p95(values):
    return quantiles(values, n=100, method='inclusive')[94]


for version in ('p22', 'p24', 'p25', 'p26'):
    folder = root / version
    sessions = {s['session']: s for s in rows(folder / 'sessions.csv')}
    points = defaultdict(dict)
    for r in rows(folder / 'markers.csv'):
        a, b = r['gap_a_ms'], r['gap_b_ms']
        valid = bool(a and b) and abs(float(a) - float(b)) <= .5
        assert valid == bool(int(r['accepted']))
        if valid:
            points[r['session']][float(r['t_s'])] = float(a) + float(r['reference_offset_ms']) - 2.5

    counts = defaultdict(int)
    prev = {}
    for r in rows(folder / 'frames.csv.gz'):
        name = r['session']
        assert counts[name] == int(r['frame'])
        counts[name] += 1
        if version == 'p26' and name == 'long_auto' and name in prev:
            rx, tx = prev[name]
            dr = int(r['rx_ms']) - rx
            dt = (int(r['send_us']) - tx) / 1000
            if dr > 44 and dt < 20:
                print('RX gap at %.2fs: RX %d ms, TX %.2f ms' % (int(r['rtp']) / 48000, dr, dt))
        prev[name] = int(r['rx_ms']), int(r['send_us'])
    for name, s in sessions.items():
        assert counts[name] == int(s['frames']) == int(s['play_events'])
        assert len(points[name]) == int(s['matched'])
        assert abs(median(points[name].values()) - float(s['median_ms'])) < .00051
    print(version, len(sessions), 'sessions,', sum(counts.values()), 'frames,',
          sum(map(len, points.values())), 'paired markers')
    for r in rows(folder / 'sr.csv'):
        assert int(r['rtp']) == int(r['elapsed_ns']) * 48000 // 10**9 + int(sessions[r['session']]['sr_offset_ms']) * 48

for name, z in points.items():
    print(name, 'median %.2f' % median(z.values()))
    if name.startswith('dose'):
        before = median(y for t, y in z.items() if 4.5 <= t <= 8)
        after = median(y for t, y in z.items() if 8.5 <= t <= 11.5)
        print('before %.3f after %.3f reduction %.3f' % (before, after, before - after))

actions = defaultdict(list)
for r in rows(folder / 'control.csv'):
    actions[r['session']].append(r)
for name in ('blind', 's20_e20', 'long_auto', 'active'):
    errors = []
    for t, value in points[name].items():
        cutoff = t + int(sessions[name]['pre_roll_ms']) / 1000
        last = next(r for r in reversed(actions[name]) if int(r['elapsed_ns']) <= cutoff * 1e9)
        errors.append(abs(value - float(last['after_ms'])))
    print(name, 'MAE %.2f P95 %.2f' % (mean(errors), p95(errors)))
drops = [int(r['source']) for r in actions['long_auto'] if r['action'] == 'skip']
print('Skipped source frames:', drops, 'total ms', 10 * len(drops))
print('Blocked checks:', sum(r['action'] == 'blocked' for r in actions['active']))
direct = [v for t, v in points['long_auto'].items() if t >= 9.5]
dense = [float(r['estimate_ms']) for r in rows(folder / 'interpolated.csv')]
for label, values in [('direct', direct), ('dense', dense)]:
    print(label, len(values), 'median %.2f P95 %.2f below 60: %d' %
          (median(values), p95(values), sum(x < 60 for x in values)))

runs = defaultdict(list)
for r in rows(root / 'p27/frames.csv.gz'):
    runs[r['run']].append(r)
for r in rows(root / 'p27/runs.csv'):
    name = r['run']
    if r['status'] != 'complete':
        print(name, r['status'])
        continue
    trace = runs[name]
    assert len(trace) == int(r['sent']) == int(r['decoded']) == int(r['play_reports'])
    delays = []
    for phase in range(10):
        dec = [int(x['decoded_us']) / 1000 for x in trace]
        clock = dec[6] + phase
        y = []
        for k in range(len(trace) - 1):
            while clock < dec[k+1]:
                clock += 10
            source = 10 * k + (30 if len(trace) == 1197 and k >= 797 else 0)
            y.append(clock - source)
            clock += 10
        delays.append(median(y[850:1150]) - median(y[450:500]))
    print(name, 'FIFO delta %.1f ms, final event median %.1f ms' %
          (median(delays), median(int(x['play_value']) for x in trace[850:1150])))
