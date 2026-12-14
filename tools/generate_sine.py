import ctypes as c,struct,math
o=c.CDLL('libopus.so.0')
o.opus_encoder_create.restype=c.c_void_p
err=c.c_int()
enc=c.c_void_p(o.opus_encoder_create(48000,2,2049,c.byref(err)))
assert enc and not err.value
buf=c.create_string_buffer(4096)
with open('sine.opuspack','wb') as f:
 for i in range(600):
  x=(c.c_int16*1920)()
  if 50<=i<550:
   for k in range(960):
    t=(i-50)*960+k
    fade=min(t,479999-t,960)/960
    x[k*2]=x[k*2+1]=round(1600*fade*math.sin(2*math.pi*440*t/48000))
  n=o.opus_encode(enc,x,960,buf,4096)
  assert 0<n<=1275
  f.write(struct.pack('<H',n)+buf.raw[:n])
