#!/usr/bin/env python3
"""Apply staged AWS security images. Requires --apply and a brief database/portal maintenance window."""
import argparse,datetime,json,os,shutil,subprocess,time
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
OVERLAY='deploy/aws-production/compose.security-20261207.yaml'
def run(args,**kw):return subprocess.run(args,check=True,**kw)
def main():
 parser=argparse.ArgumentParser(description=__doc__);parser.add_argument('--apply',action='store_true');args=parser.parse_args()
 if not args.apply:raise SystemExit('No changes. Use --apply only during the approved maintenance window; database and portal restart briefly.')
 if os.geteuid()!=0:raise SystemExit('Run as root on AWS.')
 os.umask(0o077)
 evidence=ROOT/'security/go-live-20261207'
 for name in ['patched-image-summary.json','candidate-smoke.json']:
  if not json.loads((evidence/name).read_text()).get('passed'):raise SystemExit('Required candidate acceptance did not pass: '+name)
 wrapper=ROOT/'scripts/aws-production-compose.sh';old=wrapper.read_text()
 if OVERLAY in old:raise SystemExit('Security overlay already configured. Verify running image IDs; do not blindly repeat rollout.')
 marker='-f deploy/aws-production/compose.production.yaml'
 if old.count(marker)!=1:raise SystemExit('Unexpected Compose wrapper; no changes.')
 if not (ROOT/OVERLAY).is_file():raise SystemExit('Security overlay missing.')
 stamp=datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ');backup=ROOT/'backups'/('security-rollout-'+stamp);backup.mkdir(parents=True,mode=0o700)
 shutil.copy2(wrapper,backup/wrapper.name);shutil.copy2('/etc/caddy/Caddyfile',backup/'Caddyfile')
 print('Rollback configuration:',backup,flush=True)
 run(['python3',str(ROOT/'scripts/backup-aws-production.py'),'--output-dir','/opt/froth-backups'])
 wrapper.write_text(old.replace(marker,marker+' -f '+OVERLAY));wrapper.chmod(0o755)
 compose=['sh',str(wrapper)]
 try:
  run(compose+['config','--quiet'])
  # Explicit --no-deps avoids unplanned dependency replacement. No volume deletion or data restore.
  for service in ['database','control-plane','runtime-a','runtime-b']:
   print('Refreshing '+service+'; maintenance window in progress.',flush=True)
   run(compose+['up','-d','--no-deps','--no-build','--wait','--wait-timeout','120',service])
  for attempt in range(10):
   result=subprocess.run(['python3',str(ROOT/'scripts/install-aws-production.py'),'verify'])
   if result.returncode==0:break
   if attempt==9:raise RuntimeError('Final readiness/revision verification failed')
   time.sleep(2)
  run(compose+['ps'])
  print('Security images deployed. Run public and application acceptance before Portkey cutover.',flush=True)
 except Exception:
  print('Rollout interrupted. Data was not deleted or restored. Preserve current state and review.',flush=True)
  print('Original wrapper: '+str(backup/wrapper.name),flush=True)
  print('For image rollback, restore that wrapper and recreate the four services using it. PostgreSQL major/minor version was unchanged. Never run down -v.',flush=True)
  raise
if __name__=='__main__':main()
