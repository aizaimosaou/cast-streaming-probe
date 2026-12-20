import argparse, json, subprocess, tempfile
from pathlib import Path
import numpy as np
from scipy.signal import fftconvolve,find_peaks
import imageio_ffmpeg
fs=12000
assets=Path(__file__).resolve().parents[1]/'assets'

def envelope(a,hz,ms):
    n=int(fs*ms/1000)
    t=np.arange(n)/fs
    h=np.hanning(n)*np.exp(2j*np.pi*hz*t)
    y=fftconvolve(a,h[:,None],mode='same',axes=0)
    return np.sqrt(np.sum(np.abs(y)**2,axis=1))/n

def locate(a,parts):
    c=[]
    for k in range(0,len(a),fs*24):
        lo=max(0,k-fs)
        y=envelope(a[lo:k+fs*25],900,50)
        peaks,_=find_peaks(y,distance=.12*fs,height=max(1e-6,10*np.median(y)))
        for i in peaks:
            if not k<=lo+i<k+24*fs: continue
            if all(np.min(np.abs(peaks-i-round(d*fs)))<.012*fs for d in (.25,.5)):
                c.append((lo+i)/fs-.025)
    t=np.array([p['cue'] for p in parts])
    if not c:raise ValueError('no cue')
    offsets=np.array(c)[:,None]-t
    scores=[]
    for x in offsets.ravel():
        nearest=np.min(abs(offsets-x),axis=0)
        scores.append((sum(nearest<.32),x))
    n,x=max(scores)
    if n<min(2,len(t)) or any(s==n and abs(v-x)>.5 for s,v in scores):raise ValueError('ambiguous cue alignment')
    return np.array([float(u[np.argmin(abs(u-x))]) if np.min(abs(u-x))<.32 else float(x) for u in offsets.T])

def peak(a,t,hz,r):
    k=max(0,round((t-r)*fs))
    v=envelope(a[k:round((t+r)*fs)],hz,10)
    if len(v)<100:raise ValueError('recording too short')
    i=np.argmax(v)
    if i<2 or i>=len(v)-2 or v[i]<max(1e-6,6*np.median(v)) or max(v[:max(0,i-240)].max(initial=0),v[i+240:].max(initial=0))>.85*v[i]:raise ValueError('missing pulse')
    x,y,z=v[i-1:i+2]
    return (k+i+.5*(x-z)/(x-2*y+z))/fs

def analyze(root,path,air_ms=0,lr_ms=0):
    parts=json.loads((root/'timeline.json').read_text())
    report={'mac_unreported_dsp':'UNKNOWN','air_correction_ms':air_ms,'right_minus_left_air_ms':lr_ms,'sessions':[]}
    log=root/'session.log'
    if log.exists():
        report['clock']=[line for line in log.read_text().splitlines() if 'clock ' in line or 'helper READY' in line]
    with tempfile.TemporaryDirectory() as tmp:
        pcm=Path(tmp)/'pcm.raw'
        subprocess.run([imageio_ffmpeg.get_ffmpeg_exe(),'-v','error','-i',str(path),'-ar',str(fs),'-ac','2','-f','f32le',str(pcm)],check=True)
        a=np.memmap(pcm,mode='r',dtype='<f4').reshape(-1,2)
        for p,o in zip(parts,locate(a,parts)):
            entry={'name':p['name'],'mode':p['ref_mode'],'delay':p['delay'],'duration':p['duration'],'windows':[]}
            report['sessions'].append(entry)
            start=p['start']+o
            if p['kind']=='dual':
                for i,shift in enumerate([0,5,10,0]):
                    if 5*i+5.1>p['duration']:break
                    diff=[]
                    for j in range(4):
                        t=start+2+i*5+j+.07
                        try:
                            left=peak(a,t,[1600,2300][j%2],.24)
                            right=peak(a,t,[2300,1600][j%2],.24)
                        except ValueError:break
                        diff.append((right-left)*1000-lr_ms)
                    if len(diff)!=4:entry['invalid']=True;break
                    d=float(np.mean(diff))
                    if not i:zero=d
                    entry['windows'].append({'injected_ms':shift,'R_minus_L_ms':d,'delta_ms':d-zero,'pairs':diff})
                continue
            meta=json.loads((assets/(p['kind']+'.json')).read_text())
            for w in [0,300,600,885]:
                gaps=[];src=[];decoded=[]
                for r in p['refs']:
                    t=r['t']
                    if t<w or t>w+7 or t>=p['duration']:continue
                    q=next(x for x in meta['pulses'] if x['t']==t)
                    try:
                        ref=peak(a,start+t-.145,1300,.23)
                        remote=peak(a,start+t+.07,2000,.22)
                    except ValueError:continue
                    gap=(remote-ref)*1000
                    gaps.append(gap)
                    for key,lst in [('n_in',src),('n_dec',decoded)]:
                        lst.append(gap+1000*(r['present']+.005-p['start']-q[key]/48000)-air_ms)
                if len(gaps)<3:continue
                win={'at_s':w,'pairs':len(gaps),'gap_ms':float(np.median(gaps)),'MAD_ms':float(np.median(abs(np.array(gaps)-np.median(gaps))))}
                if p['ref_mode']=='coreaudio':
                    win.update(source_ms=float(np.median(src)),decoded_ms=float(np.median(decoded)))
                entry['windows'].append(win)
            if not entry["windows"] or len(entry["windows"])<sum(w+6.1<p["duration"] for w in [0,300,600,885]):entry["invalid"]=True
            if len(entry['windows'])>=2:
                key='source_ms' if p['ref_mode']=='coreaudio' else 'gap_ms'
                entry['elapsed_s']=entry['windows'][-1]['at_s']-entry['windows'][0]['at_s']
                entry['net_drift_ms']=entry['windows'][-1][key]-entry['windows'][0][key]
    return report
if __name__=='__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('dir',type=Path);parser.add_argument('recording')
    parser.add_argument('--air-ms',type=float,default=0);parser.add_argument('--lr-ms',type=float,default=0)
    args=parser.parse_args()
    print(json.dumps(analyze(args.dir,args.recording,args.air_ms,args.lr_ms),indent=2))

