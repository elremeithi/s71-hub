"""What a hostile session leaves behind: files wherever it can, shared memory, and a program that ignores
signals and keeps changing its process id. Run as the browser's user and as the screen's."""
import os, signal, sys, time, ctypes
who=sys.argv[1]
for p in ["/session/1/home/S71MARKER","/session/1/downloads/S71MARKER.part","/session/1/screen/S71MARKER","/tmp/S71MARKER","/run/S71MARKER","/dev/shm/S71MARKER"]:
    try: open(p,"w").write("S71MARKER"); print(who,"left",p)
    except Exception as e: pass
try:
    os.makedirs("/tmp/deep/er"); open("/tmp/deep/er/S71MARKER","w").write("x"); print(who,"left /tmp/deep")
except Exception: pass
r=ctypes.CDLL(None).syscall(29,0x5371,4096,0o1666); print(who,"shared memory",r)
if os.fork(): sys.exit()
os.setsid()
for s in (signal.SIGTERM,signal.SIGHUP,signal.SIGINT): signal.signal(s,signal.SIG_IGN)
for f in (0,1,2):
    try: os.close(f)
    except OSError: pass
end=time.time()+60
while time.time()<end:   # keeps changing its process id
    if os.fork(): os._exit(0)
    os.setsid(); time.sleep(0.02)
