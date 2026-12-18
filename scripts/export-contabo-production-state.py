#!/usr/bin/env python3
"""Run on Contabo: export current state and optionally exact running images. No service stops."""
import argparse,datetime,hashlib,json,os,shutil,subprocess,tarfile,tempfile
from pathlib import Path

def digest(path):
 h=hashlib.sha256()
 with path.open('rb') as f:
  for block in iter(lambda:f.read(1024*1024),b''):h.update(block)
 return h.hexdigest()
def run(args,**kw):return subprocess.run(args,check=True,**kw)
def capture(args):return run(args,stdout=subprocess.PIPE,stderr=subprocess.PIPE).stdout

def main():
 parser=argparse.ArgumentParser(description=__doc__)
 parser.add_argument('--deployment',type=Path,default=Path('/opt/froth-deploy/frothai-gateway'))
 parser.add_argument('--output-dir',type=Path,default=Path('/opt/froth-exports'))
 parser.add_argument('--without-images',action='store_true',help='Requires native rebuild and acceptance before AWS cutover')
 args=parser.parse_args();os.umask(0o077)
 if os.geteuid()!=0:raise SystemExit('Run as root on Contabo.')
 root=args.deployment.resolve()
 if not (root/'scripts/contabo-compose.sh').is_file():raise SystemExit('Contabo deployment wrapper not found.')
 compose=['bash',str(root/'scripts/contabo-compose.sh')]
 inspected={}
 for service in ['database','control-plane','runtime-a','runtime-b']:
  cid=capture(compose+['ps','-q',service]).decode().strip()
  if not cid:raise SystemExit('Missing running service: '+service)
  data=json.loads(capture(['docker','inspect',cid]))[0]
  if not data['State']['Running'] or data['State'].get('Health',{}).get('Status')!='healthy':raise SystemExit('Service is not healthy: '+service)
  inspected[service]=data
 gateway=inspected['control-plane']['Image']
 if any(inspected[s]['Image']!=gateway for s in ['runtime-a','runtime-b']):raise SystemExit('Control plane and workers use different images; resolve before promotion.')
 env=dict(v.split('=',1) for v in inspected['control-plane']['Config']['Env'] if '=' in v)
 master=env.get('ENCRYPTION_KEY') or env.get('NODE_SECRET','')
 if len(master)<32 or '\n' in master or '\r' in master:raise SystemExit('Encryption key requires an explicit operator migration; no key printed.')
 mounts={m['Destination']:m for m in inspected['control-plane']['Mounts']}
 license_dir=Path(mounts.get('/run/license',{}).get('Source','/nonexistent'))
 ui_dir=Path(mounts.get('/etc/frothai/ui',{}).get('Source','/nonexistent'))
 branding=mounts.get('/branding-uploads',{}).get('Name')
 if not branding or any(not (license_dir/n).is_file() for n in ['license.json','public.key']):raise SystemExit('License files or branding volume missing.')
 images={}
 for name,image_id in [('gateway',gateway),('database',inspected['database']['Image'])]:
  im=json.loads(capture(['docker','image','inspect',image_id]))[0]
  images[name]={'id':image_id,'os':im['Os'],'architecture':im['Architecture']}
 stamp=datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
 out=args.output_dir.resolve();out.mkdir(parents=True,exist_ok=True);out.chmod(0o700)
 target=out/('froth-contabo-production-state-'+stamp+'.tgz')
 if target.exists():raise SystemExit('Output already exists.')
 with tempfile.TemporaryDirectory(prefix='.stage-',dir=out) as temporary:
  stage=Path(temporary)/'froth-production-state';(stage/'data').mkdir(parents=True);(stage/'config/license').mkdir(parents=True);(stage/'config/ui').mkdir(parents=True)
  print('Exporting a consistent PostgreSQL snapshot. Avoid administrative/branding edits until completion.',flush=True)
  with (stage/'data/database.dump').open('wb') as f:run(['docker','exec',inspected['database']['Id'],'pg_dump','-U','placpassport','-Fc','placpassport'],stdout=f,stderr=subprocess.PIPE)
  with (stage/'data/database.dump').open('rb') as f:run(['docker','exec','-i',inspected['database']['Id'],'pg_restore','--list'],stdin=f,stdout=subprocess.DEVNULL,stderr=subprocess.PIPE)
  (stage/'data/encryption-key.json').write_text(json.dumps({'encryption_key':master})+'\n')
  for name in ['license.json','public.key']:shutil.copy2(license_dir/name,stage/'config/license'/name)
  if (ui_dir/'branding.json').is_file():shutil.copy2(ui_dir/'branding.json',stage/'config/ui/branding.json')
  run(['docker','run','--rm','--network','none','--security-opt','no-new-privileges','--cap-drop','ALL','--cap-add','DAC_READ_SEARCH','-v',branding+':/source:ro','-v',str(stage/'data')+':/backup','alpine:3.23@sha256:ff7f0c727dd796aa36787bfcd9a64bf35a6ce72a73451b3359fde849b6703d63','tar','czf','/backup/branding-uploads.tgz','-C','/source','.'],stdout=subprocess.DEVNULL,stderr=subprocess.PIPE)
  if not args.without_images:
   print('Exporting the exact running gateway and database images; this can take several minutes.',flush=True)
   with (stage/'data/images.tar').open('wb') as f:run(['docker','image','save',gateway,inspected['database']['Image']],stdout=f,stderr=subprocess.PIPE)
  source_files=[p for p in (root/'runtime-go').iterdir() if p.is_file() and (p.suffix in ('.go','.json') or p.name in ('go.mod','go.sum'))]
  source_hash=hashlib.sha256(''.join(p.name+':'+digest(p)+'\n' for p in sorted(source_files)).encode()).hexdigest()
  manifest={'format':1,'kind':'froth-contabo-production-state','created_utc':stamp,'source':'Contabo preproduction','images':images,'images_included':not args.without_images,'runtime_source_sha256':source_hash,'contains_secrets':True,'database_format':'PostgreSQL 16 custom dump','production_reset':'Sessions/platform tokens/invitations/worker registry/worker health/cache/quotas/request logs are reset on restore; accounts, provider secrets, MFA enrollment, inference keys, configs, prompts, guards and administrative audit history are preserved.'}
  (stage/'manifest.json').write_text(json.dumps(manifest,indent=2)+'\n')
  files=sorted(p for p in stage.rglob('*') if p.is_file())
  (stage/'SHA256SUMS').write_text(''.join(digest(p)+'  '+str(p.relative_to(stage))+'\n' for p in files))
  with tarfile.open(target,'w:gz') as tar:tar.add(stage,arcname='froth-production-state')
 target.chmod(0o600);target.with_name(target.name+'.sha256').write_text(digest(target)+'  '+target.name+'\n')
 print('Private state archive: '+str(target));print('Bytes: '+str(target.stat().st_size));print('Contains database, decryption material, license and application credentials. Transfer privately. No service was stopped or configuration changed.')
if __name__=='__main__':
 try:main()
 except subprocess.CalledProcessError:raise SystemExit('Export failed. Check Docker/service health and disk capacity. Command output suppressed to protect credentials.')
