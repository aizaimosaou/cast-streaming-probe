import json,sys,tempfile,subprocess
from pathlib import Path
from measure import FS, np, envelope, peak, fftconvolve, find_peaks, imageio_ffmpeg

parts=json.loads(Path(sys.argv[1]).read_text())
with tempfile.TemporaryDirectory() as d:
    raw=Path(d)/'recording'
    subprocess.run([imageio_ffmpeg.get_ffmpeg_exe(),'-v','error','-i',sys.argv[2],'-ar','48000','-ac','2','-f','f32le',str(raw)],check=True)
    audio=np.memmap(raw,mode='r',dtype='<f4').reshape(-1,2)
    h=np.hanning(600)*np.exp(2j*np.pi*900*np.arange(600)/12000)
    triples=[]
    for a in range(0,len(audio),16*FS):
        b=max(a-FS,0)
        z=audio[b:a+17*FS:4]
        v=np.linalg.norm(fftconvolve(z,h[:,None],mode='same',axes=0),axis=1)/600
        peaks=find_peaks(v,distance=1440,height=max(1e-5,8*np.median(v)))[0]/12000
        for t in peaks:
            if not a<=b+t*FS<a+16*FS:continue
            q=t+np.arange(3)*.25
            err=peaks[np.argmin(abs(peaks[:,None]-q),axis=0)]-q
            if max(abs(err))<.012:triples.append(t+b/FS-.025+np.median(err))
    diff=np.array(triples)[:,None]-[p['cue'] for p in parts]
    if len(triples)<len(parts):raise ValueError('missing cue')
    candidates=diff[:,0]
    fits=[]
    for c in candidates:
        delta=abs(diff-c)
        offs=diff[delta.argmin(axis=0),np.arange(len(parts))]
        if np.ptp(offs)<.1:fits.append(offs)
    if len(fits)!=1:raise ValueError('ambiguous cue timeline '+str(len(fits)))
    offsets=fits[0]
    if ((abs(diff-offsets)<.080).sum(axis=0)!=1).any():raise ValueError('ambiguous local cue')
    print('triples',len(triples),'span_ms',np.ptp(offsets)*1000,flush=True)
    np.save("offsets.npy",offsets);result=[]
    for p,offset in zip(parts,offsets):
        row=dict(name=p['name'],pairs=[],missing=[])
        for r in p['refs']:
            t=r['t']
            pos=round((p['start']+offset+t)*FS)
            z=audio[pos-14400:pos+16800]
            rt=peak(envelope(z,1300,10),.155,.1)
            mt=peak(envelope(z,2000,10),rt+.22,.18) if rt is not None else None
            if mt is None:row['missing'].append(t)
            else:row['pairs'].append(dict(t=t,gap_ms=(mt-rt)*1000))
        result.append(row)
    Path(sys.argv[3]).write_text(json.dumps(result))
    print(sum(len(x['pairs']) for x in result),[(x['name'],x['missing'][:4]) for x in result if x['missing']])
    del z,audio
