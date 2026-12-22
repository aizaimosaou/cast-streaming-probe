import json, subprocess, sys, tempfile
from pathlib import Path
import numpy as np
from scipy.signal import fftconvolve, find_peaks
import imageio_ffmpeg

FS = 48000


def envelope(a, hz, ms):
    n = round(FS * ms / 1000)
    t = np.arange(n) / FS
    h = np.hanning(n) * np.exp(2j * np.pi * hz * t)
    y = fftconvolve(a, h[:, None], mode='same', axes=0)
    return np.sqrt(np.sum(np.abs(y) ** 2, axis=1)) / n


def refine(v, i):
    if i <= 0 or i >= len(v) - 1:
        return 0.0
    x, y, z = v[i - 1], v[i], v[i + 1]
    d = x - 2 * y + z
    return 0.5 * (x - z) / d if abs(d) > 1e-20 else 0.0


def near(peaks, target, tol):
    j = int(np.searchsorted(peaks, target))
    best = None
    for k in (j - 1, j):
        if 0 <= k < len(peaks) and abs(int(peaks[k]) - target) <= tol:
            if best is None or abs(int(peaks[k]) - target) < abs(best - target):
                best = int(peaks[k])
    return best


def cue_origin(a):
    y = envelope(a, 900, 50)
    peaks, _ = find_peaks(y, distance=round(0.12 * FS), height=max(1e-5, 8.0 * float(np.median(y))))
    q25 = round(0.25 * FS)
    q50 = round(0.50 * FS)
    tol = round(0.015 * FS)
    groups = []
    for g in peaks:
        g = int(g)
        p1 = near(peaks, g + q25, tol)
        p2 = near(peaks, g + q50, tol)
        if p1 is not None and p2 is not None:
            groups.append((g, p1, p2))
    if len(groups) != 1:
        raise ValueError('no unique cue group')
    centers = [p + refine(y, p) - j * q25 for j, p in enumerate(groups[0])]
    return (float(np.median(centers)) - 0.025 * FS) / FS + 1.1


def peak(v, t, r, floor=1e-5):
    k = max(0, int(round((t - r) * FS)))
    e = min(len(v), int(round((t + r) * FS)) + 1)
    if e - k < 20:
        return None
    w = v[k:e]
    i = int(np.argmax(w))
    if i < 2 or i >= len(w) - 2:
        return None
    if w[i] < max(floor, 6.0 * float(np.median(w))):
        return None
    d = round(0.020 * FS)
    left = float(w[:max(0, i - d)].max()) if i > d else 0.0
    right = float(w[i + d:].max()) if i + d < len(w) else 0.0
    if max(left, right) > 0.85 * w[i]:
        return None
    pos = (k + i + refine(w, i)) / FS

    return pos if np.isfinite(pos) else None


def main():
    meta = json.loads(Path(sys.argv[1]).read_text())
    with tempfile.TemporaryDirectory() as tmp:
        raw = Path(tmp) / 'a.raw'
        subprocess.run([imageio_ffmpeg.get_ffmpeg_exe(), '-v', 'error', '-i', sys.argv[2],
                        '-ar', str(FS), '-ac', '2', '-f', 'f32le', str(raw)], check=True)
        a = np.fromfile(raw, dtype='<f4').reshape(-1, 2).astype(np.float64)
    origin = cue_origin(a)
    y13 = envelope(a, 1300, 10)
    y20 = envelope(a, 2000, 10)
    pairs = []
    missing = []
    for p in meta['pulses']:
        t = float(p['t'])
        rt = peak(y13, origin + t - 0.145, 0.10)
        if rt is None:
            missing.append(p['t'])
            continue
        mt = peak(y20, rt + 0.220, 0.180)
        if mt is None:
            missing.append(p['t'])
            continue
        pairs.append({'t': p['t'], 'gap_ms': float((mt - rt) * 1000.0)})
    print(json.dumps({'pairs': pairs, 'missing': missing}))


if __name__ == '__main__':
    main()
