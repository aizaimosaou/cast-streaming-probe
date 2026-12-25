from pathlib import Path
s=Path('../p26/active.py').read_text()
s=s.replace('FRAMES = 18000','FRAMES = 2000').replace('range(0, 180, 32)','range(0, 20, 32)').replace('< 180]','< 20]').replace('ROOT = Path(__file__).resolve().parent',"ROOT = Path('assets')")
s=s.replace('    pcm =', '''    y=x[:n-480].copy()
    prev=519*480
    for i in range(520,620):
        a=249600+((i-520)*48000+98)//99
        first=a
        if i<619:
            win=np.lib.stride_tricks.sliding_window_view(x[a-480:a+240,0],240)[::-1,::3]
            first-=int(np.argmin(((win-x[prev+480:prev+720:3,0])**2).sum(axis=1)))
        y[i*480:i*480+480]=x[first:first+480]
        w=(.5-.5*np.cos(np.pi*np.arange(240)/239))[:,None]
        y[i*480:i*480+240]=w*x[first:first+240]+(1-w)*x[prev+480:prev+720]
        prev=first
    y[620*480:]=x[621*480:]
    x=y
    n-=480
    pcm =''').replace('range(FRAMES):','range(FRAMES-1):').replace("build('active', True)","build('squeeze', True)")
s=s.replace('pulses.append','s-=480 if t>=6.2 else 0\n        pulses.append')
exec(s)
