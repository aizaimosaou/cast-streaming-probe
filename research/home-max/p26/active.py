import ctypes as c, json, struct
from pathlib import Path
import numpy as np

FS = 48000
FRAME = 480
FRAMES = 18000
CH = 2
APP = 2051
TS = [w + j * .5 for w in range(0, 180, 32) for j in range(3, 63) if w + j * .5 < 180]
ROOT = Path(__file__).resolve().parent

o = c.CDLL('libopus.so.0')
o.opus_encoder_create.argtypes = [c.c_int, c.c_int, c.c_int, c.POINTER(c.c_int)]
o.opus_encoder_create.restype = c.c_void_p
o.opus_decoder_create.argtypes = [c.c_int, c.c_int, c.POINTER(c.c_int)]
o.opus_decoder_create.restype = c.c_void_p
o.opus_encoder_ctl.argtypes = [c.c_void_p, c.c_int]
o.opus_encoder_ctl.restype = c.c_int
o.opus_encode.argtypes = [c.c_void_p, c.c_void_p, c.c_int, c.c_void_p, c.c_int]
o.opus_encode.restype = c.c_int
o.opus_decode.argtypes = [c.c_void_p, c.c_void_p, c.c_int, c.c_void_p, c.c_int, c.c_int]
o.opus_decode.restype = c.c_int


def center(sig, guess):
    a = max(0, int(guess) - 960)
    b = min(len(sig), int(guess) + 961)
    idx = np.arange(a, b)
    z = sig[a:b, 0].astype(np.float64) / 32768.0 * np.exp(-2j * np.pi * 2000 * idx / FS)
    w = np.hanning(FRAME)
    w = w / w.sum()
    e = np.abs(np.convolve(z, w, 'same'))
    return int(a + int(np.argmax(e)))


def build(tag, bed):
    n = FRAMES * FRAME
    x = np.zeros((n, CH), dtype=np.float64)
    if bed:
        x[:] = (0.035 * np.sin(2*np.pi*330*np.arange(n)/FS) + 0.02*np.sin(2*np.pi*550*np.arange(n)/FS))[:, None]
    x[:48000]=0
    k = np.arange(FRAME)
    w = np.hanning(FRAME)
    tone = 0.18 * w * np.sin(2 * np.pi * 2000 * k / FS)
    for t in TS:
        s = round(t * FS)
        x[s:s + FRAME] += tone[:, None]
    pcm = np.ascontiguousarray(np.rint(np.clip(x, -1, 1) * 32767).astype('<i2'))
    err = c.c_int()
    enc = o.opus_encoder_create(FS, CH, APP, c.byref(err))
    assert enc and err.value == 0
    assert o.opus_encoder_ctl(enc, 4016, 0) == 0
    assert o.opus_encoder_ctl(enc, 4002, 128000) == 0
    dec = o.opus_decoder_create(FS, CH, c.byref(err))
    assert dec and err.value == 0
    out = np.zeros((n, CH), dtype='<i2')
    buf = c.create_string_buffer(4096)
    addr = c.addressof(buf)
    with open(ROOT / (tag + '.opuspack'), 'wb') as f:
        for i in range(FRAMES):
            fr = np.ascontiguousarray(pcm[i * FRAME:(i + 1) * FRAME])
            ln = o.opus_encode(enc, fr.ctypes.data, FRAME, addr, 4096)
            assert 0 < ln <= 1275
            f.write(struct.pack('<H', ln) + buf.raw[:ln])
            dn = o.opus_decode(dec, addr, ln, out[i * FRAME:(i + 1) * FRAME].ctypes.data, FRAME, 0)
            assert dn == FRAME
    pulses = []
    for t in TS:
        s = round(t * FS)
        pulses.append({'t': t, 'n_in': center(pcm, s + 240), 'n_dec': center(out, s + 360)})
    (ROOT / (tag + '.json')).write_text(json.dumps({'pulses': pulses}, indent=2) + '\n')


build('active', True)
