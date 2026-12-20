import argparse, json, subprocess, tempfile
from bisect import bisect_left, bisect_right
from pathlib import Path
import numpy as np
from scipy.signal import fftconvolve,find_peaks
import imageio_ffmpeg
fs=12000
assets=Path(__file__).resolve().parents[1]/'assets'
LONG_WINDOWS=sorted(list(range(0,630,15))+[50,55,65])

def envelope(a,hz,ms):
    n=int(fs*ms/1000)
    t=np.arange(n)/fs
    h=np.hanning(n)*np.exp(2j*np.pi*hz*t)
    y=fftconvolve(a,h[:,None],mode='same',axes=0)
    return np.sqrt(np.sum(np.abs(y)**2,axis=1))/n

def _near_peak(peaks,target,tol):
    j=int(np.searchsorted(peaks,target))
    best=None
    for k in (j-1,j):
        if 0<=k<len(peaks) and abs(int(peaks[k])-target)<tol:
            if best is None or abs(int(peaks[k])-target)<abs(best-target):
                best=int(peaks[k])
    return best

def _cue_candidates(a):
    cands={}
    n=len(a)
    step=fs*24
    tol=.012*fs
    q25=round(.25*fs)
    q50=round(.50*fs)
    def add(key,w):
        if key not in cands or w>cands[key]:cands[key]=w
    for k in range(0,n,step):
        lo=max(0,k-fs)
        hi=min(n,k+fs*25)
        if hi-lo<100:continue
        y=envelope(a[lo:hi],900,50)
        peaks,_=find_peaks(y,distance=.12*fs,height=max(1e-6,10*np.median(y)))
        peaks=np.asarray(peaks,dtype=np.int64)
        if not len(peaks):continue
        end=k+24*fs
        for i in peaks:
            g=lo+int(i)
            if g<k or g>=end:continue
            has25=_near_peak(peaks,int(i)+q25,tol) is not None
            has50=_near_peak(peaks,int(i)+q50,tol) is not None
            if has25 and has50:
                add(g,3)
            elif has25:
                # A .25 s pair can be the last two cues (first marker missing)
                # or the first two cues; the former is preferred.
                add(g-q25,2)
                add(g,1)
            elif has50:
                add(g,2)
    return cands

def locate(a,parts):
    if not parts:return np.array([],float)
    cands=_cue_candidates(a)
    if not cands:raise ValueError('no cue')
    keys=np.array(sorted(cands),dtype=np.int64)
    times=(keys/fs-.025)
    weights=np.array([cands[int(k)] for k in keys],dtype=float)
    tl=times.tolist(); wl=weights.tolist()
    t=np.array([float(p['cue']) for p in parts])
    offs=np.unique((times[:,None]-t[None,:]).ravel())
    best_score=None;best_x=None;ties=[]
    for x in offs:
        count=0;total=0.0
        for ti in t:
            c=ti+x
            lo=bisect_left(tl,c-.32)
            hi=bisect_right(tl,c+.32)
            if lo<hi:
                count+=1
                total+=max(wl[lo:hi])
        score=(count,total)
        if best_score is None or score>best_score:
            best_score=score;best_x=float(x);ties=[float(x)]
        elif score==best_score:
            ties.append(float(x))
    if any(abs(v-best_x)>.5 for v in ties):
        raise ValueError('ambiguous cue alignment')
    res=[]
    for ti in t:
        c=ti+best_x
        lo=bisect_left(tl,c-.32)
        hi=bisect_right(tl,c+.32)
        if lo<hi:
            vals=times[lo:hi]-ti
            res.append(float(vals[int(np.argmin(np.abs(vals-best_x)))]))
        else:
            res.append(best_x)
    return np.array(res,float)

def peak(a,t,hz,r):
    k=max(0,round((t-r)*fs))
    end=min(len(a),round((t+r)*fs))
    if end<=k:raise ValueError('recording too short')
    v=envelope(a[k:end],hz,10)
    if len(v)<100:raise ValueError('recording too short')
    i=int(np.argmax(v))
    if i<2 or i>=len(v)-2 or v[i]<max(1e-6,6*np.median(v)):
        raise ValueError('missing pulse')
    left=v[:max(0,i-240)]
    right=v[i+240:]
    other=max(float(left.max()) if len(left) else 0.0,
              float(right.max()) if len(right) else 0.0)
    if other>.85*v[i]:raise ValueError('missing pulse')
    x,y,z=v[i-1:i+2]
    den=x-2*y+z
    off=.5*(x-z)/den if abs(den)>1e-20 else 0.0
    pos=(k+i+off)/fs
    if not np.isfinite(pos):raise ValueError('missing pulse')
    return pos

def _mark_invalid(entry,reason,window=None):
    entry['invalid']=True
    reasons=entry.setdefault('invalid_reasons',[])
    if reason not in reasons:reasons.append(reason)
    if window is not None:
        ws=entry.setdefault('invalid_windows',[])
        if window not in ws:ws.append(window)

def analyze(root,path,air_ms=0,lr_ms=0):
    root=Path(root);path=Path(path)
    parts=json.loads((root/'timeline.json').read_text())
    report={'mac_unreported_dsp':'UNKNOWN','air_correction_ms':air_ms,'right_minus_left_air_ms':lr_ms,
            'absolute_estimates_uncalibrated':True,
            'absolute_estimates_note':'Absolute source/decoded values are uncalibrated estimates only, not absolute end-to-end latency',
            'sessions':[]}
    log=root/'session.log'
    if log.exists():
        report['clock']=[line for line in log.read_text().splitlines() if 'clock ' in line or 'helper READY' in line]
    meta_cache={}
    def load_meta(name):
        if name not in meta_cache:
            p=assets/(name+'.json')
            meta_cache[name]=json.loads(p.read_text()) if p.exists() else None
        return meta_cache[name]
    with tempfile.TemporaryDirectory() as tmp:
        pcm=Path(tmp)/'pcm.raw'
        subprocess.run([imageio_ffmpeg.get_ffmpeg_exe(),'-v','error','-i',str(path),'-ar',str(fs),'-ac','2','-f','f32le',str(pcm)],check=True)
        a=np.memmap(pcm,mode='r',dtype='<f4').reshape(-1,2)
        locate_error=None
        try:
            offsets=locate(a,parts)
        except ValueError as exc:
            offsets=[None]*len(parts)
            locate_error=str(exc)
        for p,o in zip(parts,offsets):
            entry={'name':p['name'],'mode':p['ref_mode'],'delay':p['delay'],'duration':p['duration'],'windows':[]}
            report['sessions'].append(entry)
            if o is None or not np.isfinite(o):
                _mark_invalid(entry,'cue_alignment'+((':'+locate_error) if locate_error else ''))
                continue
            start=float(p['start'])+float(o)
            duration=float(p['duration'])
            if p['kind']=='dual':
                for i,shift in enumerate([0,5,10,0]):
                    if 5*i+5.1>duration:break
                    diff=[];raw=[];missing=[]
                    for j in range(4):
                        t=2+i*5+j
                        try:
                            left=peak(a,start+t+.07,[1600,2300][j%2],.24)
                            right=peak(a,start+t+.07,[2300,1600][j%2],.24)
                        except ValueError:
                            missing.append(t)
                            continue
                        gap=(right-left)*1000
                        diff.append(gap-lr_ms)
                        raw.append({'t':t,'gap_ms':float(gap)})
                    if len(diff)!=4:
                        _mark_invalid(entry,'dual_window_incomplete',i)
                        break
                    d=float(np.mean(diff))
                    if not i:zero=d
                    win={'injected_ms':shift,'R_minus_L_ms':d,'delta_ms':d-zero,'pairs':diff,'raw_pairs':raw}
                    if missing:win['missing_t']=missing
                    entry['windows'].append(win)
                if not entry['windows']:
                    _mark_invalid(entry,'no_valid_windows')
                continue
            kind=p['kind']
            if kind in ('single','single10'):
                meta_name=kind;windows=[0]
            elif kind=='long':
                meta_name='long';windows=LONG_WINDOWS
            else:
                meta_name=kind;windows=[0]
            meta=load_meta(meta_name)
            if meta is None:
                _mark_invalid(entry,'missing_metadata')
                continue
            qmap={float(q['t']):q for q in meta.get('pulses',[])}
            rmap={float(r['t']):r for r in p.get('refs',[])}
            core=p['ref_mode']=='coreaudio'
            expected=[w for w in windows if w+6.1<duration]
            for w in windows:
                gaps=[];src=[];decoded=[];raw=[];missing=[]
                for j in range(2,7):
                    t=w+j
                    if t>=duration:continue
                    r=rmap.get(float(t))
                    q=qmap.get(float(t))
                    if r is None or q is None:
                        missing.append(t);continue
                    try:
                        ref=peak(a,start+t-.145,1300,.23)
                        remote=peak(a,start+t+.07,2000,.22)
                    except ValueError:
                        missing.append(t);continue
                    gap=(remote-ref)*1000
                    item={'t':t,'gap_ms':float(gap)}
                    if core:
                        present=r.get('present')
                        if (present is None or not np.isfinite(float(present))
                                or 'n_in' not in q or 'n_dec' not in q):
                            missing.append(t);continue
                        sv=gap+1000*(float(present)+.005-p['start']-q['n_in']/48000)-air_ms
                        dv=gap+1000*(float(present)+.005-p['start']-q['n_dec']/48000)-air_ms
                        if not (np.isfinite(sv) and np.isfinite(dv)):
                            missing.append(t);continue
                        item['source_ms']=float(sv)
                        item['decoded_ms']=float(dv)
                        src.append(float(sv));decoded.append(float(dv))
                    gaps.append(float(gap));raw.append(item)
                if len(gaps)<3:
                    if w in expected:_mark_invalid(entry,'window_missing_pairs',w)
                    continue
                med=float(np.median(gaps))
                win={'at_s':w,'pairs':len(gaps),'gap_ms':med,
                     'MAD_ms':float(np.median(abs(np.array(gaps)-med))),'raw_pairs':raw}
                if core:
                    win['source_ms']=float(np.median(src))
                    win['decoded_ms']=float(np.median(decoded))
                if missing:win['missing_t']=missing
                entry['windows'].append(win)
            got={win['at_s'] for win in entry['windows']}
            for w in expected:
                if w not in got:_mark_invalid(entry,'expected_window_missing',w)
            if not entry['windows']:
                _mark_invalid(entry,'no_valid_windows')
            if len(entry['windows'])>=2:
                key='source_ms' if core else 'gap_ms'
                entry['elapsed_s']=entry['windows'][-1]['at_s']-entry['windows'][0]['at_s']
                entry['net_drift_ms']=entry['windows'][-1][key]-entry['windows'][0][key]
    return report
if __name__=='__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('dir',type=Path);parser.add_argument('recording')
    parser.add_argument('--air-ms',type=float,default=0);parser.add_argument('--lr-ms',type=float,default=0)
    args=parser.parse_args()
    print(json.dumps(analyze(args.dir,args.recording,args.air_ms,args.lr_ms),indent=2))
