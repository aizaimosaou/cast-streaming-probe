import ctypes as c, struct, math, json, os

LIB = "libopus.so.0"
OUT_DIR = os.path.dirname(__file__)

o = c.CDLL(LIB)
o.opus_encoder_create.restype = o.opus_decoder_create.restype = c.c_void_p
o.opus_encoder_ctl.argtypes = [c.c_void_p, c.c_int, c.c_void_p]
o.opus_encoder_ctl.restype = c.c_int

SR = 48000
CH = 2
FRAME_SAMPLES = 480  # 10 ms
FRAMES = 1200        # 12 s
OPUS_APP_RESTRICTED_LOWDELAY = 2051
OPUS_GET_LOOKAHEAD_REQUEST = 4027
OPUS_SET_BITRATE_REQUEST = 4002
OPUS_SET_DTX_REQUEST = 4016

err = c.c_int()
enc = c.c_void_p(o.opus_encoder_create(SR, CH, OPUS_APP_RESTRICTED_LOWDELAY, c.byref(err)))
assert enc and err.value == 0, f"enc err={err.value}"
# disable DTX explicitly
o.opus_encoder_ctl.argtypes = [c.c_void_p, c.c_int, c.c_int]
assert o.opus_encoder_ctl(enc, OPUS_SET_DTX_REQUEST, 0) == 0
assert o.opus_encoder_ctl(enc, OPUS_SET_BITRATE_REQUEST, 128000) == 0

o.opus_encoder_ctl.argtypes = [c.c_void_p, c.c_int, c.POINTER(c.c_int32)]
lookahead = c.c_int32()
assert o.opus_encoder_ctl(enc, OPUS_GET_LOOKAHEAD_REQUEST, c.byref(lookahead)) == 0

dec = c.c_void_p(o.opus_decoder_create(SR, CH, c.byref(err)))
assert dec and err.value == 0, f"dec err={err.value}"

pulses = [200, 400, 600, 800, 1000]  # every 2.0 s
pulse_len = 480  # 10 ms pulse
freq = 1300.0

pcm_in_all = []
pcm_dec_all = []
buf = c.create_string_buffer(4096)
dec_pcm = (c.c_int16 * (FRAME_SAMPLES * CH))()

out_pack = os.path.join(OUT_DIR, "pulse_10ms_lowdelay.opuspack")
with open(out_pack, "wb") as f:
    for i in range(FRAMES):
        x = (c.c_int16 * (FRAME_SAMPLES * CH))()
        if i in pulses:
            for k in range(pulse_len):
                val = round(6000 * (math.sin(math.pi * k / pulse_len) ** 2) * math.sin(2 * math.pi * freq * k / SR))
                x[k * 2] = val
                x[k * 2 + 1] = val
        # record left channel input
        pcm_in_all.extend(x[0::2])
        n = o.opus_encode(enc, x, FRAME_SAMPLES, buf, 4096)
        assert 0 < n <= 1275, f"encode len={n}"
        f.write(struct.pack("<H", n) + buf.raw[:n])
        dn = o.opus_decode(dec, buf, n, dec_pcm, FRAME_SAMPLES, 0)
        assert dn == FRAME_SAMPLES, f"decode len={dn}"
        pcm_dec_all.extend(dec_pcm[0::2])

# Identical onset detector (20% of local peak envelope) on n_in and n_dec
def detect_onset(sig, center_sample, win=1200):
    s0 = max(0, center_sample - 240)
    s1 = min(len(sig), center_sample + win)
    seg = [abs(v) for v in sig[s0:s1]]
    pk = max(seg)
    thr = pk * 0.20
    for idx, v in enumerate(seg):
        if v >= thr:
            return s0 + idx, pk
    return -1, pk

anchors = []
for p in pulses:
    n_in, pk_in = detect_onset(pcm_in_all, p * FRAME_SAMPLES)
    n_dec, pk_dec = detect_onset(pcm_dec_all, p * FRAME_SAMPLES)
    anchors.append({
        "frame": p,
        "nominal_sample": p * FRAME_SAMPLES,
        "n_in": n_in,
        "n_dec": n_dec,
        "delta_samples": n_dec - n_in,
        "delta_ms": round((n_dec - n_in) / SR * 1000.0, 4),
        "pk_in": pk_in,
        "pk_dec": pk_dec
    })

meta = {
    "sample_rate": SR,
    "channels": CH,
    "frame_samples": FRAME_SAMPLES,
    "frame_ms": 10,
    "frames": FRAMES,
    "application": "OPUS_APPLICATION_RESTRICTED_LOWDELAY",
    "opus_get_lookahead_samples": lookahead.value,
    "opus_get_lookahead_ms": round(lookahead.value / SR * 1000.0, 4),
    "anchors": anchors
}
with open(os.path.join(OUT_DIR, "pulse_10ms_lowdelay.meta.json"), "w") as f:
    json.dump(meta, f, indent=2)
print(json.dumps(meta, indent=2))
