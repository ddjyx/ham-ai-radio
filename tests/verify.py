import subprocess as sp,sys,hashlib,tempfile
from pathlib import Path
import shutil,struct
root=Path(__file__).parent
src=Path(sys.argv[1]).resolve()
b=src.read_bytes();pos=struct.unpack_from("<I",b,0x3c)[0]
assert b[pos:pos+6]==b'PE\0\0d\x86'
print("PE AMD64",hashlib.sha256(b).hexdigest())
with tempfile.TemporaryDirectory(dir=root) as dest:
 exe=Path(dest)/'hamai.exe'
 shutil.copyfile(src,exe)
 def run(*args):
  return sp.check_output([exe,*args],timeout=35).decode('utf8').strip()
 print(run('doctor'))
 for m in ['FT4','FT8']:
  out=run('simulate',m);assert 'PASS' in out and 'QSO 2' in out;print(m,out.splitlines()[-1])
 for m in ['JT4','JT9','JT65','MSK144','Q65','FST4','FST4W','WSPR']:
  wav=root/'samples'/(m+'.wav')
  out=run('decode',m,wav,*(["14095600"] if m=="WSPR" else []))
  assert 'K1ABC' in out,(m,out)
  if m=="WSPR":assert "14.097100" in out
  print(m,out.splitlines()[0].strip())
 print('PASS FT8 noisy reference',run('decode','FT8',root/'000000_000001.wav').splitlines()[0])
 assert not (Path(dest)/'log.adi').exists()
 print('PASS no live log written')

