"""CLI integration test. Uses only loopback packets, Hamlib model 1 and offline audio."""
from pathlib import Path
import subprocess as sp, os, struct,socket,time, tempfile, json
from contextlib import closing
import sys
exe=Path(sys.argv[1]).resolve()
def run(*args,fail=False):
 r=sp.run([exe,*args],stdout=sp.PIPE,stderr=sp.STDOUT,timeout=30)
 s=r.stdout.decode("utf8",errors="replace")
 if (r.returncode!=0)!=fail: raise RuntimeError(str(args)+s)
 return s
def localport(typ):
 with closing(socket.socket(socket.AF_INET,typ)) as s:
  s.bind(("127.0.0.1",0))
  return s.getsockname()[1]
def check_guard(engine):
 port=localport(socket.SOCK_STREAM)
 proc=sp.Popen([engine/'rigctld-wsjtx.exe','-m','1','-T','127.0.0.1','-t',str(port)],stdin=sp.PIPE,stderr=sp.PIPE,stdout=sp.PIPE)
 try:
  time.sleep(.65)
  assert proc.poll() is None
  with socket.create_connection(("127.0.0.1",port),timeout=3) as s:
   io=s.makefile("rb")
   def cat(c):
    s.sendall((c+"\n").encode())
    return io.readline().strip()
   for act in ['timeout','eof','clean']:
    g=sp.Popen([exe,"_ptt_guard",str(port),"1050"],stdin=sp.PIPE,stdout=sp.PIPE)
    assert g.stdout.readline().strip()==b'READY'
    assert cat('T 1')==b'RPRT 0' and cat('t')==b'1'
    if act=='eof':g.stdin.close()
    if act=='clean':assert cat("T 0")==b'RPRT 0';g.stdin.write(b'K');g.stdin.flush()
    g.wait(timeout=4)
    assert cat('t')==b'0',act
    print('PASS guard',act)
 finally:proc.terminate();proc.wait()
def check_bridge(name):
 port=localport(socket.SOCK_DGRAM)
 p=sp.Popen([exe,'bridge',name,str(port)],stdin=sp.DEVNULL,stdout=sp.PIPE,stderr=sp.STDOUT)
 dest=('127.0.0.1',port)
 def text(b):return struct.pack('>I',len(b))+b
 def frame(t):return struct.pack('>III',0xadbccbda,3,t)+text(name.encode())
 q=frame(2)+struct.pack('>BIidI',1,45000,-13,.2,1225)+text(b'~')+text(b'CQ K1ABC FN42')+b'\0\0'
 log=frame(12)+text(b'<ADIF_VER:5>3.1.4 <EOH>\r\n<CALL:5>K1ABC <MODE:3>FT8 <EOR>')
 try:
  with closing(socket.socket(socket.AF_INET,socket.SOCK_DGRAM)) as s:
   s.settimeout(4)
   hdr=p.stdout.readline();assert b"UDP" in hdr,hdr
   deadline=time.time()+6
   while time.time()<deadline:
    if p.poll()!=None:raise RuntimeError(p.stdout.read())
    s.sendto(q,dest);s.sendto(log,dest);time.sleep(.2)
    if (exe.parent/'bridge.adi').exists():break
   run('stop')
   b,addr=s.recvfrom(600);assert b==frame(8)+b'\0',b
   o=p.communicate(timeout=6)[0];assert b'CQ K1ABC FN42' in o and p.returncode==0,o
   print("PASS",name,"Decode + LoggedADIF + HaltTx")
   run("reset-stop")
   (exe.parent/'bridge.adi').unlink()
 finally:
  if p.poll()==None:p.terminate();p.wait()
with tempfile.TemporaryDirectory(dir=Path(__file__).parent) as temp:
 dest=Path(temp)/"便携 HAM"
 run("install",dest)
 exe=dest/'hamai.exe'
 run("install",dest)
 print('PASS install + reinstall with Unicode and space')
 assert 'PASS' in run('doctor')
 assert 'PKTUSB' in run('doctor')
 assert 'Dummy' in run('rigs','Dummy')
 assert '145000000' in run('rig')
 run('stop');run('monitor',fail=True);run('reset-stop');run('auto',fail=True);run('auto','--tx',fail=True)
 run('ai','use','ollama');assert json.loads((dest/'station.json').read_text(encoding="utf8"))['Provider']=='ollama';run('ai','use','local')
 print("PASS CLI config, dummy, default TX lock, STOP, provider")
 check_guard(next(dest.glob("engine-*")))
 for name in ['wsjtx','jtdx']:check_bridge(name)


