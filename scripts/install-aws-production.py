#!/usr/bin/env python3
"""First installation on Ubuntu EC2 using approved Contabo state. No DNS/public ingress writes."""
import argparse,base64,datetime,hashlib,json,os,platform,re,secrets,shutil,socket,ssl,subprocess,tarfile,tempfile,time,urllib.request,urllib.error,fcntl,ipaddress
from pathlib import Path,PurePosixPath
ROOT=Path(__file__).resolve().parents[1]
PROJECT=os.environ.get('FROTH_PRODUCTION_PROJECT','frothai-prod')
GATEWAY_IMAGE='frothai-production-gateway:20261205'
DATABASE_IMAGE='frothai-production-postgres:20261205'
class InstallError(Exception):pass

def digest(path):
 h=hashlib.sha256()
 with Path(path).open('rb') as f:
  for block in iter(lambda:f.read(1024*1024),b''):h.update(block)
 return h.hexdigest()
def run(args,**kw):return subprocess.run(args,check=True,**kw)
def capture(args,**kw):return run(args,stdout=subprocess.PIPE,stderr=subprocess.PIPE,**kw).stdout
def compose(*args,**kw):return capture(['sh',str(ROOT/'scripts/aws-production-compose.sh'),*args],**kw)
def log(message):print('[Froth AWS] '+message,flush=True)
def atomic_json(path,data):
 temp=path.with_name(path.name+'.tmp');temp.write_text(json.dumps(data,indent=2)+'\n');temp.chmod(0o600);temp.replace(path)
def archive_members(archive):
 with tarfile.open(archive,'r:gz') as t:
  entries=t.getmembers()
  if len(entries)>10000:raise InstallError('Unexpected state archive member count.')
  seen=set();total=0
  for m in entries:
   p=PurePosixPath(m.name)
   if p.is_absolute() or '..' in p.parts or not p.parts or p.parts[0]!='froth-production-state':raise InstallError('Unsafe state archive path.')
   if m.name in seen or not (m.isfile() or m.isdir()):raise InstallError('Duplicate, linked or special state archive member.')
   seen.add(m.name);total+=m.size
  if total>shutil.disk_usage(ROOT).free-1024**3:raise InstallError('Insufficient free disk for state extraction; leave at least 1 GiB spare.')
  return entries

def extract_state(archive,directory):
 entries=archive_members(archive)
 with tarfile.open(archive,'r:gz') as t:
  for m in entries:
   target=directory.joinpath(*PurePosixPath(m.name).parts)
   if m.isdir():target.mkdir(parents=True,exist_ok=True);target.chmod(0o700)
   else:
    target.parent.mkdir(parents=True,exist_ok=True)
    with t.extractfile(m) as src,target.open('xb') as dst:shutil.copyfileobj(src,dst)
    target.chmod(0o600)
 state=directory/'froth-production-state'
 expected={}
 for line in (state/'SHA256SUMS').read_text().splitlines():
  value,name=line.split('  ',1);p=PurePosixPath(name)
  if not re.fullmatch('[0-9a-f]{64}',value) or p.is_absolute() or '..' in p.parts or name in expected:raise InstallError('Invalid state checksum manifest.')
  expected[name]=value
 actual={str(p.relative_to(state)) for p in state.rglob('*') if p.is_file() and p.name!='SHA256SUMS'}
 if actual!=set(expected):raise InstallError('State archive has missing or unlisted files.')
 for name,value in expected.items():
  if digest(state/name)!=value:raise InstallError('State archive checksum failure.')
 manifest=json.loads((state/'manifest.json').read_text())
 if manifest.get('format')!=1 or manifest.get('kind')!='froth-contabo-production-state':raise InstallError('This is not an approved Contabo production-state export. Do not use the old Mac bundle.')
 return state,manifest

def verify_license(state):
 envelope=json.loads((state/'config/license/license.json').read_text())
 payload=base64.b64decode(envelope['payload'],validate=True);signature=base64.b64decode(envelope['signature'],validate=True)
 public=base64.b64decode((state/'config/license/public.key').read_text().strip(),validate=True)
 if len(public)!=32 or len(signature)!=64:raise InstallError('Invalid license verification material.')
 with tempfile.TemporaryDirectory(prefix='froth-license-') as folder:
  p=Path(folder);(p/'key.der').write_bytes(bytes.fromhex('302a300506032b6570032100')+public);(p/'payload').write_bytes(payload);(p/'signature').write_bytes(signature)
  capture(['openssl','pkeyutl','-verify','-pubin','-keyform','DER','-inkey',str(p/'key.der'),'-rawin','-in',str(p/'payload'),'-sigfile',str(p/'signature')])
 claims=json.loads(payload);now=datetime.datetime.now(datetime.timezone.utc)
 dt=lambda key:datetime.datetime.fromisoformat(claims[key].replace('Z','+00:00'))
 start=dt('not_before');expiry=dt('expires_at');issued=dt('issued_at')
 try:anniversary=start.replace(year=start.year+1)
 except ValueError:anniversary=start.replace(year=start.year+1,month=3,day=1)
 if expiry>anniversary or issued>now+datetime.timedelta(minutes=5):raise InstallError('Invalid license issue time or term greater than one year.')
 if claims.get('version')!=1 or claims.get('product')!='FrothAI Gateway' or not claims.get('license_id') or not claims.get('customer') or not dt('not_before')<=now<dt('expires_at'):raise InstallError('License is not currently valid for FrothAI Gateway.')

def dotenv_value(value):
 if '\n' in value or '\r' in value:raise InstallError('Newlines in encryption material require operator migration.')
 return json.dumps(value,ensure_ascii=False).replace('$','$$')

def prepare_environment(state):
 master=json.loads((state/'data/encryption-key.json').read_text())['encryption_key']
 if not isinstance(master,str) or len(master)<32:raise InstallError('Missing source encryption material.')
 settings={'DATABASE_PASSWORD':secrets.token_hex(32),'DB_APP_PASSWORD':secrets.token_hex(32),'NODE_SECRET':secrets.token_hex(32),'ENCRYPTION_KEY':master,'WORKER_A_TOKEN':secrets.token_hex(32),'WORKER_B_TOKEN':secrets.token_hex(32),'TEMP_MODE':'false'}
 network=ipaddress.ip_network(os.environ.get('FROTH_SUBNET','172.29.60.0/24'))
 gateway=ipaddress.ip_address(os.environ.get('FROTH_GATEWAY','172.29.60.1'))
 if network.version!=4 or gateway not in network or gateway in (network.network_address,network.broadcast_address):raise InstallError('Choose an IPv4 Docker subnet and usable gateway inside it.')
 settings.update(FROTH_SUBNET=str(network),FROTH_GATEWAY=str(gateway),FROTH_TRUSTED_PROXY_CIDRS=os.environ.get('FROTH_TRUSTED_PROXY_CIDRS',str(gateway)+'/32,127.0.0.1/32,::1/128'))
 for cidr in settings['FROTH_TRUSTED_PROXY_CIDRS'].split(','):ipaddress.ip_network(cidr.strip())
 env=ROOT/'.env'
 with env.open('x') as f:
  for key,value in settings.items():f.write(key+'='+dotenv_value(value)+'\n')
 env.chmod(0o600)
 for folder in ['config','config/license','config/ui']:(ROOT/folder).mkdir(parents=True,exist_ok=True);(ROOT/folder).chmod(0o755)
 for name in ['license.json','public.key']:
  shutil.copy2(state/'config/license'/name,ROOT/'config/license'/name);(ROOT/'config/license'/name).chmod(0o644)
 if (state/'config/ui/branding.json').is_file():
  shutil.copy2(state/'config/ui/branding.json',ROOT/'config/ui/branding.json');(ROOT/'config/ui/branding.json').chmod(0o644)
 return master

def preflight():
 if platform.system()!='Linux' or os.geteuid()!=0:raise InstallError('Run this installer as root on the Ubuntu EC2 host.')
 os_release=Path('/etc/os-release').read_text()
 if not re.search(r'^ID=ubuntu$',os_release,re.M) or not re.search(r'^VERSION_ID="?24\.04"?$',os_release,re.M):raise InstallError('This release installer targets Ubuntu 24.04 LTS.')
 for command in ['docker','openssl','curl','tar']:
  if not shutil.which(command):raise InstallError('Missing prerequisite: '+command+'. Run scripts/install-ubuntu-prereqs.sh first.')
 capture(['docker','info','--format','{{.ServerVersion}}']);capture(['docker','compose','version'])
 if not re.fullmatch('[a-z0-9][a-z0-9_-]*',PROJECT):raise InstallError('Invalid production Compose project name.')
 log('Ubuntu and Docker available. Production Compose project: '+PROJECT)

CLEANUP_SQL="""
DELETE FROM tokens WHERE kind <> 'api';
DELETE FROM invitations;
DELETE FROM nodes;
DELETE FROM cache;
DELETE FROM quotas;
DELETE FROM events WHERE data::jsonb->>'type'='request';
WITH removed AS (DELETE FROM resources WHERE kind='worker_registry' RETURNING workspace,data)
DELETE FROM secrets s USING removed r WHERE s.workspace=r.workspace AND s.id=(r.data::jsonb->>'secret_ref');
DO $$ BEGIN IF to_regclass('public.user_mfa') IS NOT NULL THEN
 UPDATE user_mfa SET pending='',pending_expires=0;
END IF; END $$;
INSERT INTO events(id,workspace,created,data)
SELECT 'aws_migration_'||extract(epoch from clock_timestamp())::text,id,extract(epoch from now())::bigint,
 json_build_object('id','aws_migration','type','audit','action','deployment.promoted','subject','AWS production','source','Contabo preproduction','created',extract(epoch from now())::bigint)::text
FROM workspaces ORDER BY id LIMIT 1;
"""

def verify_private():
 ctx=ssl.create_default_context(cafile=str(ROOT/'certs/ca.crt'));revisions=[]
 for port,role in [(8334,'control-plane'),(8134,'data-plane'),(8144,'data-plane')]:
  with urllib.request.urlopen('https://127.0.0.1:'+str(port)+'/_froth/ready',context=ctx,timeout=10) as r:body=json.load(r)
  if body.get('ready') is not True or body.get('role')!=role:raise InstallError('Readiness failed on port '+str(port))
  if role=='data-plane':
   revisions.append(body.get('revision'))
   if body.get('telemetry_spool_errors',0) or body.get('telemetry_dropped',0):raise InstallError('Worker telemetry errors require review.')
 if not revisions[0] or revisions[0]!=revisions[1]:raise InstallError('Worker config revisions differ; wait for synchronization and verify again.')
 with urllib.request.urlopen('https://127.0.0.1:8334/api/deployment',context=ctx,timeout=10) as r:body=json.load(r)
 if body.get('initialized') is not True or body.get('temporary_mode') is not False:raise InstallError('Expected restored, initialized production company.')
 log('PASS: initialized control plane and two ready workers with matching revision; TLS verified.')
 return revisions[0]

def install(args):
 archive=args.state_archive.resolve()
 sidecar=Path(str(archive)+'.sha256')
 if not sidecar.is_file():raise InstallError('State archive .sha256 sidecar is required.')
 expected=sidecar.read_text().split()[0]
 if not re.fullmatch('[0-9a-f]{64}',expected) or digest(archive)!=expected:raise InstallError('State archive checksum mismatch.')
 record_dir=ROOT/'.production-install';record_dir.mkdir(mode=0o700,exist_ok=True)
 record_path=record_dir/'state.json'
 record=json.loads(record_path.read_text()) if record_path.exists() else {'archive_sha256':expected,'phase':'new'}
 if record.get('archive_sha256')!=expected:raise InstallError('Different migration archive from prior attempt; operator review required.')
 if record.get('phase')=='complete':verify_private();log('Installation already complete; no restore repeated.');return
 if record.get('phase')=='new':
  if (ROOT/'.env').exists():raise InstallError('Existing .env detected. Use a clean production directory; old Mac/Contabo environment will not be overwritten.')
  existing=capture(['docker','ps','-a','-q','--filter','label=com.docker.compose.project='+PROJECT]).decode().strip()
  volumes=capture(['docker','volume','ls','-q','--filter','label=com.docker.compose.project='+PROJECT]).decode().strip()
  if existing or volumes:raise InstallError('Existing production project containers/volumes detected; first-install restore refused.')
  for port in [8334,8134,8144]:
   with socket.socket() as s:
    try:s.bind(('127.0.0.1',port))
    except OSError:raise InstallError('Host port already occupied: '+str(port))
 with tempfile.TemporaryDirectory(prefix='migration-',dir=record_dir) as folder:
  state,manifest=extract_state(archive,Path(folder));verify_license(state)
  if record['phase']=='new':
   atomic_json(record_dir/'source-manifest.json',manifest)
   prepare_environment(state)
   record['phase']='environment';atomic_json(record_path,record)
  compose('config','--quiet')
  if record['phase']=='environment':
   if args.image_mode=='promoted':
    if not manifest.get('images_included') or not (state/'data/images.tar').is_file():raise InstallError('Promoted image mode requires an export including images. Rebuild mode needs explicit release acceptance.')
    arch=capture(['docker','info','--format','{{.Architecture}}']).decode().strip();arch={'aarch64':'arm64','x86_64':'amd64'}.get(arch,arch)
    for info in manifest['images'].values():
     if info.get('os')!='linux' or info.get('architecture')!=arch:raise InstallError('Exported image architecture differs from EC2; use --image-mode build and repeat preproduction acceptance before public cutover.')
    log('Loading exact preproduction images.');capture(['docker','image','load','--input',str(state/'data/images.tar')])
    for name,tag in [('gateway',GATEWAY_IMAGE),('database',DATABASE_IMAGE)]:capture(['docker','tag',manifest['images'][name]['id'],tag])
   else:
    log('Building source release natively. This is a new artifact; repeat acceptance before publication.')
    run(['sh',str(ROOT/'scripts/aws-production-compose.sh'),'build','control-plane','database'])
   log('Generating fresh production-internal TLS certificates.')
   capture(['sh',str(ROOT/'deploy/aws-production/generate-internal-tls.sh')])
   env={**os.environ,'COMPOSE_PROJECT_NAME':PROJECT};capture(['sh',str(ROOT/'scripts/prepare-native-tls.sh')],env=env)
   record['phase']='images';atomic_json(record_path,record)
  if record['phase']=='images':
   compose('up','-d','--no-build','--wait','--wait-timeout','120','database')
   tables=compose('exec','-T','database','psql','-U','placpassport','-d','placpassport','-Atc',"SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE'").decode().strip()
   if tables!='0':raise InstallError('Target DB contains tables; restore refused. If a prior restore completed before interruption, follow manual recovery instructions.')
   compose('exec','-T','database','psql','-U','placpassport','-d','placpassport','-v','ON_ERROR_STOP=1',input=b"DO $$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='frothai_app') THEN CREATE ROLE frothai_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS; END IF; END $$;")
   log('Restoring Contabo PostgreSQL snapshot into the empty production database.')
   with (state/'data/database.dump').open('rb') as f:compose('exec','-T','database','pg_restore','-U','placpassport','-d','placpassport','--no-owner','--no-privileges','--exit-on-error','--single-transaction',stdin=f)
   record['phase']='restored';atomic_json(record_path,record)
  if record['phase']=='restored':
   # Verify provider secrets decrypt without returning any plaintext secrets.
   master=json.loads((state/'data/encryption-key.json').read_text())['encryption_key']
   quoted="'"+master.replace("'","''")+"'"
   sql="SELECT count(*) FROM secrets WHERE pgp_sym_decrypt(decode(ciphertext,'base64'),"+quoted+") IS NOT NULL;"
   compose('exec','-T','database','psql','-U','placpassport','-d','placpassport','-v','ON_ERROR_STOP=1',input=sql.encode())
   compose('exec','-T','database','psql','-U','placpassport','-d','placpassport','-v','ON_ERROR_STOP=1','--single-transaction',input=CLEANUP_SQL.encode())
   # Validate the branding archive before extracting into the new empty volume.
   with tarfile.open(state/'data/branding-uploads.tgz','r:gz') as branding:
    for item in branding:
     if item.name.startswith('/') or '..' in PurePosixPath(item.name).parts or not (item.isfile() or item.isdir()):raise InstallError('Unsafe branding archive path.')
   compose('create','--no-build','control-plane')
   capture(['docker','run','--rm','--network','none','--security-opt','no-new-privileges','--cap-drop','ALL','--cap-add','CHOWN','--cap-add','DAC_OVERRIDE','--cap-add','FOWNER','-v',str(state/'data')+':/backup:ro','-v',PROJECT+'_branding-uploads:/target','alpine:3.23@sha256:ff7f0c727dd796aa36787bfcd9a64bf35a6ce72a73451b3359fde849b6703d63','sh','-c','tar xzf /backup/branding-uploads.tgz -C /target && chown -R 65532:65532 /target'])
   record['phase']='sanitized';atomic_json(record_path,record)
  if record['phase']=='sanitized':
   log('Starting production control plane and both workers on loopback TLS ports.')
   compose('up','-d','--no-build','--wait','--wait-timeout','180','control-plane','runtime-a','runtime-b')
   for attempt in range(10):
    try:revision=verify_private();break
    except (InstallError,OSError,urllib.error.URLError):
     if attempt==9:raise
     time.sleep(2)
   record.update(phase='complete',image_mode=args.image_mode,revision=revision,completed_utc=datetime.datetime.now(datetime.timezone.utc).isoformat());atomic_json(record_path,record)
 log('Private installation complete. No DNS or Caddy change was made. Run acceptance, backup, then publish explicitly.')

def main():
 parser=argparse.ArgumentParser(description=__doc__);sub=parser.add_subparsers(dest='command',required=True)
 sub.add_parser('preflight');sub.add_parser('verify')
 p=sub.add_parser('install');p.add_argument('--state-archive',required=True,type=Path);p.add_argument('--image-mode',choices=['promoted','build'],default='promoted')
 args=parser.parse_args();os.umask(0o077);preflight()
 if args.command=='install':
  lock_path=ROOT/'.production-install.lock'
  with lock_path.open('a') as lock:
   try:fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
   except BlockingIOError:raise InstallError('Another production installation is running.')
   install(args)
 elif args.command=='verify':verify_private()
if __name__=='__main__':
 try:main()
 except InstallError as e:raise SystemExit(str(e))
 except subprocess.CalledProcessError as e:raise SystemExit('Deployment command failed (exit '+str(e.returncode)+'). No destructive cleanup was performed. Review the last printed phase and operator guide; sensitive command output was suppressed.')
 except (OSError,ValueError,KeyError,tarfile.TarError):raise SystemExit('Deployment failed: inspect files, permissions, archive format and service connectivity. No automatic database deletion or public exposure occurred.')
