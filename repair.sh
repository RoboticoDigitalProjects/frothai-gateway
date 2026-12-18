#!/bin/bash
# Run on the AWS gateway as root. No database or container-image changes.
set -euo pipefail
cd /opt/froth-deploy/frothai-gateway
python3 - <<'PY'
import datetime,hashlib,os,re,shutil,subprocess,tempfile,urllib.request
from pathlib import Path
if os.geteuid()!=0:raise SystemExit('Run as root on AWS.')
root=Path.cwd();config=Path('/etc/caddy/Caddyfile');text=config.read_text()
pattern=re.compile(r'(?m)^(\s*reverse_proxy\s+https://127\.0\.0\.1:(?:8334|8134|8144)[^\n]*\{\s*)$')
if len(pattern.findall(text))!=2:raise SystemExit('Expected two local gateway proxy blocks; operator review needed.')
# Preserve existing directives; refuse conflicting ones rather than silently overriding.
hosts=re.findall(r'(?m)^\s*header_up\s+Host\s+(.+)$',text)
if hosts and (len(hosts)!=2 or any(v.strip()!='{http.request.host}' for v in hosts)):raise SystemExit('Existing custom Host setting requires review.')
updated=text if hosts else pattern.sub(lambda m:m.group(0)+'\n            header_up Host {http.request.host}',text)
expected={'froth-lockup.svg':'3e36d41baa9648b5adf952c6947e557b31716b068ad0e3036a491a1d679fe73f','froth-mark.svg':'a74aeeb23a4d34f2997d560e8f1fcfc6e12da913c91c42c979d9a89bb323d33c','logo.svg':'b659778126845535dec0a274f902deac0be4cb09e799b48865561ef69554b47c'}
with tempfile.TemporaryDirectory(prefix='froth-ui-repair-') as temporary:
 stage=Path(temporary)
 for name,digest in expected.items():
  with urllib.request.urlopen('https://frothaigw.placsoft.in/branding/assets/'+name,timeout=30) as r:data=r.read(5*1024*1024)
  if hashlib.sha256(data).hexdigest()!=digest:raise SystemExit('Logo checksum mismatch: '+name+'; no repair applied.')
  (stage/name).write_bytes(data)
 stamp=datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
 backup=root/'backups'/('public-ui-'+stamp);backup.mkdir(parents=True,mode=0o700)
 shutil.copy2(config,backup/'Caddyfile')
 assets=root/'config/ui/assets';assets.mkdir(parents=True,exist_ok=True);assets.chmod(0o755)
 for name in expected:
  destination=assets/name
  if destination.exists():shutil.copy2(destination,backup/name)
  shutil.copyfile(stage/name,destination);destination.chmod(0o644)
 try:
  config.write_text(updated)
  subprocess.run(['caddy','fmt','--overwrite',str(config)],check=True,stdout=subprocess.DEVNULL)
  subprocess.run(['caddy','validate','--config',str(config),'--adapter','caddyfile'],check=True)
  subprocess.run(['systemctl','reload','caddy'],check=True)
 except Exception:
  shutil.copy2(backup/'Caddyfile',config)
  subprocess.run(['systemctl','reload','caddy'],check=False)
  raise
 print('Repair complete. Public hostname preserved; verified stock logos restored.')
 print('Backup:',backup)
PY
curl --fail --silent --show-error -o /dev/null -w 'Logo HTTP %{http_code}\n' https://frothaigw.roboticodigital.com/branding/assets/froth-lockup.svg
printf '\nOrigin check (an empty login should say incorrect credentials, not cross-origin):\n'
curl --silent --show-error --max-time 20 -X POST https://frothaigw.roboticodigital.com/api/auth/login -H 'Origin: https://frothaigw.roboticodigital.com' -H 'Content-Type: application/json' --data '{}'
printf '\nHard-refresh the browser and sign in with your existing account.\n'

