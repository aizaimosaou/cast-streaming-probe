import ctypes as c,struct,math
o=c.CDLL('libopus.so.0')
o.opus_encoder_create.restype=o.opus_decoder_create.restype=c.c_void_p
err=c.c_int()
enc=c.c_void_p(o.opus_encoder_create(48000,2,2049,c.byref(err)))
assert enc and not err.value
dec=c.c_void_p(o.opus_decoder_create(48000,2,c.byref(err)))
assert dec and not err.value
buf=c.create_string_buffer(4096)
pcm=(c.c_int16*1920)()
pulses=[100,200,300,400,500]
peaks=[]
with open('pulse.opuspack','wb') as f:
 for i in range(600):
  x=(c.c_int16*1920)()
  if i in pulses:
   for k in range(576):
    x[k*2]=x[k*2+1]=round(3500*math.sin(math.pi*k/576)**2*math.sin(2*math.pi*2000*k/48000))
  n=o.opus_encode(enc,x,960,buf,4096)
  assert 0<n<=1275
  f.write(struct.pack('<H',n)+buf.raw[:n])
  assert o.opus_decode(dec,buf,n,pcm,960,0)==960
  if max(map(abs,pcm))>1500: peaks.append(i*960+max(range(960),key=lambda k:abs(pcm[k*2])))
print(peaks)
assert len(peaks)==5
assert [p//960 for p in peaks]==pulses
