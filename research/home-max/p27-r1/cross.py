import numpy as np, json,subprocess,imageio_ffmpeg
from pathlib import Path
sr=24000
a=np.frombuffer(subprocess.check_output([imageio_ffmpeg.get_ffmpeg_exe(),'-v','error','-i',str(next(Path('..').glob('*.m4a'))),'-ar',str(sr),'-ac','1','-f','f32le','-']),dtype='<f4')
print(len(a)/sr,flush=True)
def center(t,h,l,r):
 k=round(t*sr);x=a[k+round(l*sr)-120:k+round(r*sr)+120]
 z=x*np.exp(2j*np.pi*h*np.arange(len(x))/sr)
 y=abs(np.convolve(z,np.hanning(240),mode='valid'))
 return (k+round(l*sr)+np.argmax(y))/sr,round(y.max(),6)
out={}
for p,off in zip(json.load(open('bundle/timeline.json')),np.load('offsets.npy')):
 d={}
 for m in p['refs']:
  t=m['t'];ref,pk=center(m['present']+off+.005,1300,-.035,.035)
  ma,mp=center(ref,2000,.085,.36)
  d[t]=[(ma-ref)*1000,pk,mp,ref,ma]
 out[p['name']]=d
json.dump(out,open('cross.json','w'))
