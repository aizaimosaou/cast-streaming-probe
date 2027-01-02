import json,re,csv,sys
from collections import Counter,defaultdict
from pathlib import Path as P
def audit(root):
 plan={'check':1600,'natural':6600,'low':1600,'high':1600,'back':1600,'loss':1600,'hold':1600,'sustain':30000}
 parts=sum([json.loads((root/f).read_bytes()) for f in ('preflight.json','timeline.json')],[])
 assert [x['name'] for x in parts]==list(plan)
 results={}
 for x in parts:
  n=x['name'];d=root/n;total=plan[n]
  assert x['result']=='completed' and x['wait_ms']==(3600 if n=='sustain' else 1600)
  assert x['delay']==(15 if n=='check' else 100 if n=='high' else 20) and x['early_ms']==30 and x['sr_offset_ms']==0
  def read(f):
   with (d/(f+'.csv')).open() as s:yield from csv.DictReader(s)
  assert [int(r['source_sample']) for r in read('send')]==list(range(0,total*480,480))
  count=Counter(); actions=defaultdict(list);seq=[];inc=[];releases=[];requests=set();writes=defaultdict(list)
  for r in read('trace'):
   a=r['action']; f=int(r['frame']); t=int(r['rel_ns']); k=int(r['seq_or_packet'])
   count[a]+=1
   if a in ('first','drop','hold'):inc.append(f)
   if a in ('first','drop','hold','retry'):seq.append(k)
   if a=='release':releases.append((f,k))
   if a=='nack':requests.add(f)
   if a=='retry':assert f in requests
   if a in ('first','retry','release'):writes[f].append((t,a,k))
   actions[a].append((f,k))
  assert inc==list(range(total)) and all((b-a)%65536==1 for a,b in zip(seq,seq[1:]))
  assert [f for f,k in actions['drop']]==([350,650,651,652,901,1201,1202,1203] if n in ('low','high') else list(range(600,670)) if n=='loss' else [])
  assert releases==actions['hold'] and [f for f,k in releases]==(list(range(600,670)) if n=='hold' else [])
  assert count['feedback'] and (count['mute']>0)==(n=='back')
  evidence=(d/'evidence').read_text()
  assert 'result ok' in evidence and int(re.search(r'retransmits=(\d+)',evidence)[1])==count['retry']
  rx={};play=set()
  for row in read('events'):
   f=int(row['frame'])
   if row['kind']=='2':rx.setdefault(f,int(row['arrival_rel_ns']))
   if row['kind']=='0':play.add(f)
  assert rx and play
  labels=Counter();detail={}
  for f in range(total):
   opts=[a for t,a,k in writes[f]]
   label='no_rx_report' if f not in rx else 'ambiguous' if len(opts)>1 else opts[0] if opts else 'check_clock'
   labels[label]+=1
   if label!='first' or f in requests or len(writes[f])>1:detail[f]=[label,f in play,writes[f]]
  results[n]=dict(actions=count,rx=len(rx),play=len(play),possible=labels,exceptions=detail)
 return results
if __name__=='__main__':print(json.dumps(audit(P(sys.argv[1])),indent=2))
