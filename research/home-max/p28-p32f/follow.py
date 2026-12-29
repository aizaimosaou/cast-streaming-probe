import phase
from pathlib import Path
import numpy as np
from quota import quota
from heapq import heappush,heappop
from predict import predict,reserve
root=Path(__file__).parent
def run(delay,back,early,ready,baseline,budget,wall,lag,mode,late=False,track=True):
 shift=0
 base=81.224-baseline
 last_ack=0
 first=59950-ready-early
 agenda=[first+shift]
 offsets=[]
 q=[]
 anchor=None
 used=goal=peak=0.
 due=-1
 seen={}
 hist=[]
 raw=[]
 consumed=set()
 top=0
 trace=[]
 for i in range(len(delay)):
  target=i*10+used
  if target>=len(delay)*10:break
  j=int(target//10) if wall else i
  while q and q[0][0]<=target:
   at,k,rx=heappop(q)
   last_ack=at
   if 150<=k<260:offsets.append(at-rx)
   if k>=150:
    if (anchor is None and abs(at-first)<300) or (track and agenda and abs(at-agenda[0])<1200):
     seen[k]=rx
     for h in (k,k+1):
      if h in seen and h-1 in seen and seen[h]-seen[h-1]>=35:
       measured=seen[h]+float(np.median(offsets))
       if anchor is None:
        anchor=measured
        hist.append((anchor,anchor))
        raw=[first]+[u for u,_ in predict(anchor,len(delay)*10+1000)]
        agenda=raw.copy()
       elif track and h not in consumed and len(raw)>0:
        j0=min(range(min(4,len(agenda))),key=lambda v:abs(agenda[v]-measured))
        if raw[j0]!=first and all(x!=raw[j0] for x,_ in hist) and abs(agenda[j0]-measured)<80:
         phase.update(hist,raw[j0],measured)
         agenda=[a0 if a0-target<1000 else phase.predict(hist,e) for a0,e in zip(agenda,raw)]
       consumed.add(h)
       break
    if rx-k*10>peak:
     peak=rx-k*10
     if due<0:due=at+300
  if mode in ('integrated','fast','adaptive') and i==271 and not late and base>60:goal=min(5,base-57)
  if due>=0 and target>=due:
   due=-1
   new=min(peak-68,81.224-baseline+peak-63-55)
   if mode not in ('C','safe','adaptive'):new=quota(peak,base)
   if mode in ('safe','adaptive'):new=min(new,quota(peak,base))
   if new>=goal+3:goal=new
  while agenda and target>agenda[0]+300+budget*50:
   agenda.pop(0)
   if raw:raw.pop(0)
  extra=0.
  if budget and agenda and target>agenda[0]-160-budget*50:
   extra=max(reserve(target,u,budget) for u in agenda[:3])
  arrival=max(top,target+delay[j])
  top=arrival
  if np.isfinite(back[j]):
   at=max(target,arrival+back[j]+(lag if i>=300 else 0)-(early if i>=100 else 0))
   heappush(q,(at,i,arrival))
  trace.append((target,arrival,used,extra))
  step=.4 if mode in ('fast','guarded','safe','adaptive') and goal-used>20 and extra==0 else .2
  if mode!='C' and target-last_ack>180:step=0
  used+=min(step,max(-.2,goal-extra-used))
 return np.array(trace).T,anchor,len(hist)
def score(z,init,y0,extended=False):
 t,a,u,extra=z
 loss=np.maximum.accumulate(np.maximum(0,a-np.arange(len(a))*10-init))
 y=y0+loss-u
 mask=t>=1500
 return [loss[-1],max(np.diff(loss)),y[mask].mean(),np.mean(y[mask]>60),np.percentile(y[mask],95),min(y[mask]-y0),u[-1]]+([max(y[mask]),np.mean(extra[mask]),max(extra[mask])] if extended else [])
