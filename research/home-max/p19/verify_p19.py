import array, json, math, os, statistics, subprocess, time

FFMPEG = "ffmpeg"
FFPROBE = "ffprobe"
BASE = os.path.dirname(os.path.abspath(__file__))

def probe(path):
    cmd = [FFPROBE, "-v", "quiet", "-print_format", "json", "-show_format", "-show_streams", path]
    d = json.loads(subprocess.check_output(cmd, text=True))
    st, fmt = d["streams"][0], d["format"]
    return {
        "codec": st.get("codec_name"),
        "sr": int(st.get("sample_rate", 0)),
        "ch": int(st.get("channels", 0)),
        "dur": float(fmt.get("duration", 0)),
        "creation_time": fmt.get("tags", {}).get("creation_time", "N/A"),
    }

def decode_48k_stereo(path):
    cmd = [FFMPEG, "-v", "error", "-i", path, "-f", "s16le", "-acodec", "pcm_s16le", "-ar", "48000", "-ac", "2", "pipe:1"]
    raw = subprocess.check_output(cmd)
    arr = array.array("h")
    arr.frombytes(raw)
    L, R = arr[0::2], arr[1::2]
    clip_l = sum(1 for x in L if x >= 32767 or x <= -32768)
    clip_r = sum(1 for x in R if x >= 32767 or x <= -32768)
    return L, R, clip_l, clip_r

def make_hann(N):
    return [0.5 * (1.0 - math.cos(2.0 * math.pi * k / N)) for k in range(N)]

def goertzel_win(sig, start, N, coeff, hann):
    u = 0.0
    v = 0.0
    for k in range(N):
        w = sig[start + k] * hann[k] + coeff * u - v
        v = u
        u = w
    val = u * u + v * v - coeff * u * v
    return math.sqrt(val) if val > 0.0 else 0.0

def env_slice(L, R, s0, s1, freq, sr, N, hop, hann, mode="energy"):
    coeff = 2.0 * math.cos(2.0 * math.pi * freq / sr)
    out = []
    pos = max(0, s0)
    limit = min(s1, len(L) - N)
    while pos <= limit:
        if mode == "energy":
            el = goertzel_win(L, pos, N, coeff, hann)
            er = goertzel_win(R, pos, N, coeff, hann)
            out.append(math.hypot(el, er))
        elif mode == "L":
            out.append(goertzel_win(L, pos, N, coeff, hann))
        else:
            out.append(goertzel_win(R, pos, N, coeff, hann))
        pos += hop
    return out

def find_coarse_refs(L, R, sr, n_rounds):
    # Decimate 3x to 16 kHz for super-fast coarse search
    L16 = L[::3]
    R16 = R[::3]
    sr16 = 16000
    N = 160      # 10 ms
    hop = 160    # 10 ms hop
    hann = make_hann(N)
    e13 = env_slice(L16, R16, 0, len(L16) - N, 1300.0, sr16, N, hop, hann, "energy")
    step_2s = 200   # 2000ms / 10ms
    step_16s = 1600 # 16000ms / 10ms
    span = (n_rounds - 1) * step_16s + 4 * step_2s
    best_score, best_t0 = -1.0, 0
    for t0 in range(0, len(e13) - span):
        s = 0.0
        for r in range(n_rounds):
            base = t0 + r * step_16s
            for k in range(5):
                idx = base + k * step_2s
                s += e13[idx]
        if s > best_score:
            best_score = s
            best_t0 = t0
    return best_t0 * hop * 3  # back to 48kHz samples

def analyze_file(name, targets):
    t_start = time.time()
    path = os.path.join(BASE, name)
    info = probe(path)
    L, R, clip_l, clip_r = decode_48k_stereo(path)
    sr = 48000
    print(f"=== {name} ===")
    print(f"meta: codec={info['codec']} sr={info['sr']} ch={info['ch']} dur={info['dur']:.2f}s created={info['creation_time']} clip_L={clip_l} clip_R={clip_r}")
    t0_samp = find_coarse_refs(L, R, sr, len(targets))
    print(f"coarse_first_ref_s={t0_samp/sr:.4f}s")

    # Stage 1: per round, 2ms hop (96 samples) across [-120ms, +480ms] to lock approximate 1300Hz & 2000Hz positions (blind to target!)
    N = 480 # 10ms Hann at 48kHz
    hann = make_hann(N)
    hop_c = 96 # 2 ms
    pre_s = int(0.120 * sr)
    post_s = int(0.480 * sr)

    # Stage 2: fine 0.25ms hop (12 samples) in +/- 25ms around each locked peak
    hop_f = 12 # 0.25 ms
    ms_f = hop_f * 1000.0 / sr
    fine_rad_s = int(0.025 * sr)

    round_results = []
    for r_idx, tgt in enumerate(targets):
        # Coarse scan for 5 pulses
        c13, c20 = [], []
        centers = [t0_samp + r_idx * 16 * sr + k * 2 * sr for k in range(5)]
        for c in centers:
            c13.append(env_slice(L, R, c - pre_s, c + post_s, 1300.0, sr, N, hop_c, hann, "energy"))
            c20.append(env_slice(L, R, c - pre_s, c + post_s, 2000.0, sr, N, hop_c, hann, "energy"))
        mlen = min(len(x) for x in c13)
        med13 = [statistics.median(c13[k][i] for k in range(5)) for i in range(mlen)]
        med20 = [statistics.median(c20[k][i] for k in range(5)) for i in range(mlen)]
        # Ref near pre_s (index ~60, +/- 15 = +/-30ms)
        ref_c_idx = max(range(40, 80), key=lambda i: med13[i])
        # Speaker searched blindly across entire [-120ms, +480ms]
        spk_c_idx = max(range(0, mlen), key=lambda i: med20[i])
        ref_rel_s = ref_c_idx * hop_c - pre_s
        spk_rel_s = spk_c_idx * hop_c - pre_s

        def fine_measure(mode):
            peaks, onsets, xcorrs = [], [], []
            for c in centers:
                r0 = c + ref_rel_s - fine_rad_s
                r1 = c + ref_rel_s + fine_rad_s
                s0 = c + spk_rel_s - fine_rad_s
                s1 = c + spk_rel_s + fine_rad_s
                e13 = env_slice(L, R, r0, r1, 1300.0, sr, N, hop_f, hann, mode)
                e20 = env_slice(L, R, s0, s1, 2000.0, sr, N, hop_f, hann, mode)
                i13 = max(range(len(e13)), key=lambda i: e13[i])
                i20 = max(range(len(e20)), key=lambda i: e20[i])
                t13_pk = r0 + i13 * hop_f
                t20_pk = s0 + i20 * hop_f
                peaks.append((t20_pk - t13_pk) * 1000.0 / sr)

                def onset_pos(env, pk):
                    thr = env[pk] * 0.20
                    lo = max(0, pk - int(18 / ms_f))
                    for i in range(lo, pk + 1):
                        if env[i] >= thr:
                            return i
                    return pk
                o13 = onset_pos(e13, i13)
                o20 = onset_pos(e20, i20)
                onsets.append(((s0 + o20 * hop_f) - (r0 + o13 * hop_f)) * 1000.0 / sr)

                # Cross-correlation of envelopes (e13 vs e20)
                best_lag, best_cc = i20 - i13, -1.0
                rad = int(8 / ms_f)
                for lag in range((i20 - i13) - rad, (i20 - i13) + rad + 1):
                    acc = 0.0
                    for j, val in enumerate(e13):
                        idx = j + lag
                        if 0 <= idx < len(e20):
                            acc += val * e20[idx]
                    if acc > best_cc:
                        best_cc = acc
                        best_lag = lag
                xcorrs.append(((s0 - r0) + best_lag * hop_f) * 1000.0 / sr)
            return peaks, onsets, xcorrs

        peaks, onsets, xcorrs = fine_measure("energy")
        _, onsetsL, _ = fine_measure("L")
        _, onsetsR, _ = fine_measure("R")

        pm, om, xm = statistics.median(peaks), statistics.median(onsets), statistics.median(xcorrs)
        xrng = max(xcorrs) - min(xcorrs)
        omL, omR = statistics.median(onsetsL), statistics.median(onsetsR)
        round_results.append((tgt, pm, om, xm, xrng, omL, omR))
        print(f"R{r_idx+1} ({tgt:3d}ms) | peak={pm:6.2f} | onset20={om:6.2f} | xcorr={xm:6.2f} (range={xrng:.2f}) | L={omL:6.2f} R={omR:6.2f} | xcorr5={[round(x,2) for x in xcorrs]}")

    print(f"elapsed={time.time()-t_start:.2f}s")
    return round_results

resA = analyze_file("A.m4a", [400, 100, 100, 400])
print("--- A group summary ---")
for idx, label in [(1, "peak"), (2, "onset20"), (3, "xcorr")]:
    d = ((resA[0][idx] + resA[3][idx]) - (resA[1][idx] + resA[2][idx])) / 2.0
    print(f"  {label:8s}: sym_delta(400-100)={d:.2f} ms (exp 300) | A4-A1={resA[3][idx]-resA[0][idx]:+.2f} | A3-A2={resA[2][idx]-resA[1][idx]:+.2f}")

print()
resB = analyze_file("B.m4a", [100, 60, 40, 20, 40, 60, 100])
print("--- B group summary ---")
for idx, label in [(1, "peak"), (2, "onset20"), (3, "xcorr")]:
    v100 = (resB[0][idx] + resB[6][idx]) / 2.0
    v60 = (resB[1][idx] + resB[5][idx]) / 2.0
    v40 = (resB[2][idx] + resB[4][idx]) / 2.0
    v20 = resB[3][idx]
    print(f"  {label:8s}: 100->20={v100-v20:.2f} (exp 80) | 60->20={v60-v20:.2f} (exp 40) | 40->20={v40-v20:.2f} (exp 20) | B3->B4={resB[2][idx]-v20:.2f} | B4->B5={resB[4][idx]-v20:.2f} | 100_sym_diff={resB[6][idx]-resB[0][idx]:+.2f}")
