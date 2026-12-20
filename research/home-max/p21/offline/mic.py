import json, re, sys
from pathlib import Path
import numpy as np

root = Path(sys.argv[1])
log = (root/'session.log').read_text()
offset = int(re.search(r'clock offset_ns=(-?\d+)', log)[1])
a = np.loadtxt(root/'mic.csv', delimiter=',', skiprows=1, ndmin=2)
times = (a[:,0] + offset)*1e-9 + .005
if len(times)<2 or np.any(np.diff(times)<=0):
    raise ValueError('invalid microphone timebase')

def peak(center, col):
    lo, hi = np.searchsorted(times, [center-.11,center+.16])
    if hi-lo<60 or np.max(np.diff(times[lo:hi]))>.005:
        return None
    v=a[lo:hi,col]
    i=int(np.argmax(v))
    if i==0 or i==len(v)-1 or v[i]<=max(1e-10,16*np.median(v)):
        return None
    if max(v[:max(0,i-10)].max(initial=0),v[i+11:].max(initial=0))>.72*v[i]:
        return None
    x,y,z=v[i-1:i+2]
    return times[lo+i]+.001*(x-z)/(x-2*y+z)

out=[]
for p in json.loads((root/'timeline.json').read_text()):
    if p['result']!='completed' or p['ref_mode']!='coreaudio':
        continue
    pairs=[]
    if p['kind']=='dual':
        for j in range(4):
            center=p['start']+2+j+.06
            l=peak(center,4+j%2)
            r=peak(center,5-j%2)
            if l is not None and r is not None:
                pairs.append(dict(t=2+j,right_minus_left_ms=(r-l)*1000))
    else:
        for ref in p['refs']:
            local=peak(ref['present']+.005,2)
            remote=peak(p['start']+ref['t']+.06,3)
            if local is not None and remote is not None:
                pairs.append(dict(t=ref['t'],gap_ms=(remote-local)*1000))
    out.append(dict(name=p['name'],expected=4 if p['kind']=='dual' else len(p['refs']),pairs=pairs))
print(json.dumps(dict(relative_only=True,mac_input_clock_gaps=int(sum(np.diff(times)>.005)),sessions=out),indent=2))
