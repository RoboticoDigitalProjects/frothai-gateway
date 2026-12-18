#!/usr/bin/env python3
"""Private full recovery backup for the AWS installation. No service changes."""
import argparse,datetime,hashlib,json,os,shutil,subprocess,tarfile,tempfile
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def capture(args):return subprocess.check_output(args,stderr=subprocess.PIPE)
def digest(p):
 h=hashlib.sha256()
 with p.open('rb') as f:
  for b in iter(lambda:f.read(1024*1024),b''):h.update(b)
 return h.hexdigest()
def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--output-dir',type=Path,default=ROOT/'backups');args=p.parse_args();os.umask(0o077)
 if os.geteuid()!=0:raise SystemExit('Run as root on the production host.')
 compose=['sh',str(ROOT/'scripts/aws-production-compose.sh')]
 cid=capture(compose+['ps','-q','database']).decode().strip()
 if not cid:raise SystemExit('Production database is not running.')
 cp=capture(compose+['ps','-q','control-plane']).decode().strip()
 if not cp:raise SystemExit('Production control plane is not running.')
 info=json.loads(capture(['docker','inspect',cp]))[0]
 branding=next(m['Name'] for m in info['Mounts'] if m['Destination']=='/branding-uploads')
 stamp=datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ');out=args.output_dir.resolve();out.mkdir(parents=True,exist_ok=True);out.chmod(0o700)
 archive=out/('froth-aws-recovery-'+stamp+'.tgz')
 if archive.exists():raise SystemExit('Backup already exists.')
 with tempfile.TemporaryDirectory(dir=out,prefix='.backup-') as d:
  stage=Path(d)/'froth-aws-recovery';stage.mkdir()
  for name in ['.env','config/license','config/ui','certs','.production-install']:
   source=ROOT/name;target=stage/name
   if not source.exists():raise SystemExit('Required recovery material missing: '+name)
   target.parent.mkdir(parents=True,exist_ok=True)
   if source.is_dir():shutil.copytree(source,target)
   else:shutil.copy2(source,target)
  with (stage/'database.dump').open('wb') as f:subprocess.run(['docker','exec',cid,'pg_dump','-U','placpassport','-Fc','placpassport'],stdout=f,stderr=subprocess.PIPE,check=True)
  with (stage/'database.dump').open('rb') as f:subprocess.run(['docker','exec','-i',cid,'pg_restore','--list'],stdin=f,stdout=subprocess.DEVNULL,stderr=subprocess.PIPE,check=True)
  capture(['docker','run','--rm','--network','none','--cap-drop','ALL','--cap-add','DAC_READ_SEARCH','--security-opt','no-new-privileges','-v',branding+':/source:ro','-v',str(stage)+':/backup','alpine:3.23@sha256:ff7f0c727dd796aa36787bfcd9a64bf35a6ce72a73451b3359fde849b6703d63','tar','czf','/backup/branding-uploads.tgz','-C','/source','.'])
  details={}
  for service in ['database','control-plane','runtime-a','runtime-b']:
   ident=capture(compose+['ps','-q',service]).decode().strip();details[service]=json.loads(capture(['docker','inspect',ident]))[0]['Image']
  (stage/'manifest.json').write_text(json.dumps({'kind':'froth-aws-recovery','created_utc':stamp,'images':details,'contains_secrets':True},indent=2)+'\n')
  (stage/'SHA256SUMS').write_text(''.join(digest(f)+'  '+str(f.relative_to(stage))+'\n' for f in sorted(stage.rglob('*')) if f.is_file()))
  with tarfile.open(archive,'w:gz') as t:t.add(stage,arcname=stage.name)
 archive.chmod(0o600);Path(str(archive)+'.sha256').write_text(digest(archive)+'  '+archive.name+'\n')
 print('Private recovery backup: '+str(archive));print('Copy securely off this VM. Includes decryption keys and credentials. Caddy public certificate storage and Docker images are not included; retain the release/private image export separately.')
if __name__=='__main__':
 try:main()
 except subprocess.CalledProcessError:raise SystemExit('Backup failed. Inspect service health/disk capacity; sensitive command output suppressed.')
