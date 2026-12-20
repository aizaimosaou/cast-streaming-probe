from pathlib import Path
import ctypes as c, struct, json
import numpy as np
from scipy.signal import sosfilt,butter
root=Path(__file__).resolve().parent
o=c.CDLL('libopus.so.0')
o.opus_encoder_create.restype=o.opus_decoder_create.restype=c.c_void_p
rate=48000
n=960
noise=butter(3,[150,750],fs=rate,btype='bandpass',output='sos')
windows=sorted(list(range(0,630,15))+[50,55,65])
def build(name,length,pulses,n=960):
    err=c.c_int()
    enc=c.c_void_p(o.opus_encoder_create(rate,2,2051,c.byref(err)))
    assert enc and not err.value
    dec=c.c_void_p(o.opus_decoder_create(rate,2,c.byref(err)))
    assert dec and not err.value
    for k,v in [(4016,0),(4002,96000)]:
        assert not o.opus_encoder_ctl(enc,k,v)
    ahead=c.c_int()
    assert not o.opus_encoder_ctl(enc,4027,c.byref(ahead))
    rng=np.random.default_rng(1901)
    buf=c.create_string_buffer(4096)
    decoded=np.empty((n,2),np.int16)
    with (root/(name+'.opuspack')).open('wb') as f:
        for sec in range(length):
            x=np.zeros(rate)
            if name=='long':
                x=sosfilt(noise,rng.normal(size=rate))
                x*=.063/x.std()
                x[:960]*=np.linspace(0,1,960)
                x[-960:]*=np.linspace(1,0,960)
                for w in windows:
                    if w<=sec<w+8:
                        x*=.063
            active=[]
            for p in pulses:
                if int(p['t'])!=sec:continue
                idx=round((p['t']-sec)*rate)
                t=np.arange(480)
                x[idx:idx+480]+=.32*np.sin(np.pi*t/480)**2*np.sin(2*np.pi*p['hz']*t/rate)
                active.append((p,idx))
            pcm=np.repeat(np.clip(x*32767,-32767,32767).astype(np.int16),2).reshape(rate//n,2*n)
            out=np.empty(rate,np.int16)
            for j,b in enumerate(pcm):
                sz=o.opus_encode(enc,c.c_void_p(b.ctypes.data),n,buf,4096)
                assert 0<sz<=1275
                f.write(struct.pack('<H',sz)+buf.raw[:sz])
                assert o.opus_decode(dec,buf,sz,c.c_void_p(decoded.ctypes.data),n,0)==n
                out[j*n:(j+1)*n]=decoded[:,0]
            for p,idx in active:
                def peak(a):
                    v=a[idx:idx+800].astype(float)**2
                    return sec*rate+idx+int(np.argmax(np.convolve(v,np.hanning(480),'same')))
                p.update(n_in=peak(pcm.reshape(-1,2)[:,0]),n_dec=peak(out))
                assert abs(p['n_dec']-p['n_in']-ahead.value)<12
    (root/(name+'.json')).write_text(json.dumps(dict(samples=ahead.value,pulses=pulses),indent=2))
    print(name, length, len(pulses),ahead.value,flush=True)
    o.opus_encoder_destroy(enc)
    o.opus_decoder_destroy(dec)
build('single',8,[dict(t=i,hz=2000) for i in range(2,7)])
build('single10',8,[dict(t=i,hz=2000) for i in range(2,7)],480)
for side in range(2):
    build(['left','right'][side],24,[dict(t=2+5*w+j+side*ms/1000,hz=[1600,2300][(j+side)%2],ms=ms) for w,ms in enumerate((0,5,10,0)) for j in range(4)])
build('long',630,[dict(t=w+j,hz=2000) for w in windows for j in range(2,7)])
