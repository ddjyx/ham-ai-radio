"""Run with Python 3 after extraction. No installer or registry access."""
from pathlib import Path
import re, hashlib, zipfile, subprocess
base=Path(__file__).resolve().parent
root=base.parent/'ws'
b=root/'bin'
seen=set()
def add(file):
    if file in seen: return
    seen.add(file)
    raw=subprocess.check_output(['objdump','-p',file]).decode(errors='replace')
    for name in re.findall(r'DLL Name: ([^\s]+)',raw):
        if (b/name).exists(): add(b/name)
for name in ('jt9','ft8code','wsprd','rigctl-wsjtx','rigctld-wsjtx'):
    add(b/(name+'.exe'))
for name in ['AUTHORS','COPYING','THANKS','README']:
    seen.add(root/'share/doc/wsjtx'/name)
for name in ['cty.dat','cty.dat_copyright.txt']:
    seen.add(root/'share/wsjtx'/name)
up=base.parent/'wsjtx-3.0.2/lib'
matrix=re.findall(r'"([0-9a-fA-F]{23})"',(up/'ft8/ldpc_174_91_c_generator.f90').read_text())
mask=re.findall('[01]',(up/'ft4/genft4.f90').read_text().split('data rvec/')[1].split('/')[0])
assert len(matrix)==83 and len(mask)==77
(base/'matrix.txt').write_text('\n'.join(matrix+[''.join(mask)]))
with zipfile.ZipFile(base/'engine.zip','w',zipfile.ZIP_DEFLATED,compresslevel=6) as z:
    for f in sorted(seen):
        z.write(f,f.name)
        print(f.name, f.stat().st_size)
print('size', (base/'engine.zip').stat().st_size)


with zipfile.ZipFile(base/'engine.zip','a',zipfile.ZIP_DEFLATED) as z:
    for f in (base.parent/'licenses').iterdir():z.write(f,f.name)
