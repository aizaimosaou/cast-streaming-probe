from follow import *
rx,ar,src=np.loadtxt(root/'p32-seed.csv',skiprows=1,delimiter=',',unpack=True)
out=[]
for drift in [0,8,30,-30]:
 path=np.resize((rx-src)[300:5500],360000)
 back=np.resize((ar-rx)[300:5500],360000)
 path[:300]=rx[:300]-src[:300]
 back[:300]=ar[:300]-rx[:300]
 def block(k,length):
  z=slice(k,k+int(length/10)+1)
  path[z]=np.maximum(path[z],20+length-10*np.arange(len(path[z])))
 for e in [58380]+[u for u,_ in predict(58380,3599900)]:
  k=round((e-50+round((e-58380)/60000)*drift)/10)
  if k<len(path):block(k,45)
 for k in range(23000,360000,60000):
  block(k,85)
  block(k+24000,135)
  back[k-10:k+90]=np.nan
  back[k+24000:k+24040]+=300
 for track in (False,True):
  budget=10
  z,anchor,hits=run(path,back,30,1570,20,budget,True,0,'safe',track=track)
  assert anchor is not None
  assert max(abs(np.diff(z[2])))<.400001
  end=63.
  for v in z[1]:end=max(end,v)+10
  windows=[anchor]+[e for e,_ in predict(anchor,3599900)]
  full=sum(z[3,np.searchsorted(z[0],e-50)]>=budget-.01 for e in windows) if budget else 0
  event_times=[e+round((e-58380)/60000)*drift for e in [58380]+[u for u,_ in predict(58380,3599900)] if e+round((e-58380)/60000)*drift<3599900]
  actual=sum(z[3,np.searchsorted(z[0],e-50+round((e-58380)/60000)*drift)]>=budget-.01 for e in [58380]+[u for u,_ in predict(58380,3599900)] if e+round((e-58380)/60000)*drift<3599900) if budget else 0

  stats=score(z,63,64.05)
  if track:
   for length in (24000,48000,71000):
    u,_,_=run(path[:length+200],back[:length+200],30,1570,20,10,True,0,'safe')
    assert np.allclose(z[:,:length],u[:,:length])
  assert abs(end-63-10*len(z[1])-stats[0])<1e-5
  out.append([drift,track,hits,anchor,len(event_times),full,actual,*stats])
  print(drift,track,hits,len(event_times),actual,np.round(stats,2))
