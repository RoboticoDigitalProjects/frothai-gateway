import base64,datetime,hashlib,importlib.util,json,os,shutil,subprocess,tarfile,tempfile,time,types
from pathlib import Path
ROOT=Path(__file__).resolve().parents[2]
if os.environ.get('FROTH_AWS_MIGRATION_QA')!='1':raise SystemExit('Set FROTH_AWS_MIGRATION_QA=1 on a development machine only. Requires QA gateway and database images; uses loopback ports 8334/8134/8144.')
PROJECT='froth-aws-migration-qa'
WORK=Path(tempfile.mkdtemp(prefix='froth-aws-release-qa-',dir='/tmp'))
def run(a,**k):return subprocess.run(a,check=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE,**k).stdout
spec=importlib.util.spec_from_file_location('aws_install',ROOT/'scripts/install-aws-production.py');m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
net='froth-aws-source-qa';db='froth-aws-source-db-qa';cp='froth-aws-source-cp-qa';master='qa-only-$back\\slash-key-'+'a'*40
if run(['docker','ps','-a','-q','--filter','label=com.docker.compose.project='+PROJECT]).strip() or run(['docker','ps','-a','-q','--filter','name=froth-aws-source-']).strip():raise SystemExit('QA resources already exist; inspect before running.')
try:
 run(['docker','network','create',net])
 run(['docker','run','-d','--name',db,'--network',net,'--network-alias','database','-e','POSTGRES_USER=placpassport','-e','POSTGRES_DB=placpassport','-e','POSTGRES_PASSWORD=qa-only-source-password','frothai-ai-postgres:local'])
 for _ in range(60):
  if subprocess.run(['docker','exec',db,'pg_isready','-U','placpassport'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL).returncode==0:break
  time.sleep(.3)
 run(['docker','run','-d','--name',cp,'--network',net,'-e','APP_ROLE=control-plane','-e','SINGLE_COMPANY_MODE=true','-e','AI_ONLY_MODE=true','-e','DB_HOST=database','-e','DB_PASSWORD=qa-only-source-password','-e','NODE_SECRET='+master,'frothai-aws-production-qa:20261205'])
 sqlcmd=['docker','exec','-i',db,'psql','-U','placpassport','-d','placpassport','-v','ON_ERROR_STOP=1','-At']
 for _ in range(60):
  try:
   if run(sqlcmd,input=b"SELECT count(*) FROM user_mfa;").strip()==b'0':break
  except subprocess.CalledProcessError:pass
  time.sleep(.3)
 sql="""INSERT INTO users VALUES('qa-user','migration@example.test','not-a-real-hash','Migration QA');
 INSERT INTO companies(id,name,created) VALUES('qa-company','QA company',1);
 INSERT INTO workspaces(id,owner,name,company_id) VALUES('qa-ws','qa-user','QA','qa-company');
 INSERT INTO deployment_settings VALUES('company_scope','qa-ws') ON CONFLICT(id) DO UPDATE SET value='qa-ws';
 INSERT INTO tokens(digest,user_id,workspace,kind,name,expires,created) VALUES ('keep-inference','qa-user','qa-ws','api','QA inference',9999999999,1),('remove-session','qa-user','qa-ws','session','QA session',9999999999,1),('remove-platform','qa-user','qa-ws','platform','QA platform',9999999999,1);
 INSERT INTO resources VALUES('qa-provider','qa-ws','providers','{"id":"qa-provider","name":"QA provider","model":"qa-model","vendor":"custom","adapter":"openai","base_url":"https://models.example.test/v1","enabled":false,"secret_ref":"qa-secret"}'),('runtime-a','qa-ws','worker_registry','{"id":"runtime-a","secret_ref":"runtime-a","enabled":true,"url":"https://old.example.test"}'),('qa-config','qa-ws','pipelines','{"id":"qa-config","alias":"qa-model","provider_id":"qa-provider","enabled":false,"revision":12,"source_id":"pc-kb-que-2ad49a"}');
 INSERT INTO secrets SELECT 'qa-secret','qa-ws',encode(pgp_sym_encrypt('qa-provider-secret',KEY),'base64');
 INSERT INTO secrets SELECT 'runtime-a','qa-ws',encode(pgp_sym_encrypt('qa-old-node-token',KEY),'base64');
 INSERT INTO events VALUES('keep-audit','qa-ws',1,'{"type":"audit"}'),('remove-request','qa-ws',1,'{"type":"request"}');
 INSERT INTO cache VALUES('old-cache','qa-ws',9999999999,'{}');INSERT INTO quotas VALUES('old-quota',1);
 INSERT INTO user_mfa(user_id,secret,pending,pending_expires,enabled_at) VALUES('qa-user','qa-enrolled-ciphertext','qa-pending',9999999999,1);
 """.replace('KEY',"'"+master.replace("'","''")+"'")
 run(sqlcmd,input=sql.encode())
 run(['docker','stop',cp])
 state=WORK/'state/froth-production-state';(state/'data').mkdir(parents=True);(state/'config/license').mkdir(parents=True);(state/'config/ui').mkdir(parents=True)
 (state/'data/database.dump').write_bytes(run(['docker','exec',db,'pg_dump','-U','placpassport','-Fc','placpassport']))
 (state/'data/encryption-key.json').write_text(json.dumps({'encryption_key':master}))
 shutil.copyfile(ROOT/'config/ui/branding.json',state/'config/ui/branding.json')
 with tarfile.open(state/'data/branding-uploads.tgz','w:gz'):pass
 private=WORK/'test-issuer.key';run(['openssl','genpkey','-algorithm','ED25519','-out',str(private)])
 pub=run(['openssl','pkey','-in',str(private),'-pubout','-outform','DER'])[-32:]
 (state/'config/license/public.key').write_text(base64.b64encode(pub).decode())
 now=datetime.datetime.now(datetime.timezone.utc);claims={'version':1,'product':'FrothAI Gateway','license_id':'qa-only','customer':'QA only','issued_at':now.isoformat(),'not_before':(now-datetime.timedelta(days=1)).isoformat(),'expires_at':(now+datetime.timedelta(days=30)).isoformat()}
 payload=json.dumps(claims).encode();(WORK/'payload').write_bytes(payload);sig=run(['openssl','pkeyutl','-sign','-inkey',str(private),'-rawin','-in',str(WORK/'payload')]);(state/'config/license/license.json').write_text(json.dumps({'payload':base64.b64encode(payload).decode(),'signature':base64.b64encode(sig).decode()}))
 images={}
 for name,tag in [('gateway','frothai-aws-production-qa:20261205'),('database','frothai-ai-postgres:local')]:
  im=json.loads(run(['docker','image','inspect',tag]))[0];images[name]={'id':im['Id'],'os':im['Os'],'architecture':im['Architecture']}
 (state/'data/images.tar').write_bytes(run(['docker','image','save',*[x['id'] for x in images.values()]]))
 (state/'manifest.json').write_text(json.dumps({'format':1,'kind':'froth-contabo-production-state','images_included':True,'images':images}))
 (state/'SHA256SUMS').write_text(''.join(m.digest(p)+'  '+str(p.relative_to(state))+'\n' for p in sorted(state.rglob('*')) if p.is_file()))
 archive=WORK/'fixture-state.tgz'
 with tarfile.open(archive,'w:gz') as t:t.add(state,arcname=state.name)
 Path(str(archive)+'.sha256').write_text(m.digest(archive)+'  '+archive.name+'\n')
 target=WORK/'production';target.mkdir()
 for name in ['compose.yaml','compose.license.yaml','scripts/aws-production-compose.sh','scripts/prepare-native-tls.sh','deploy/aws-production/compose.production.yaml','deploy/aws-production/generate-internal-tls.sh']:
  dest=target/name;dest.parent.mkdir(parents=True,exist_ok=True);shutil.copyfile(ROOT/name,dest)
 # All volumes and containers belong to a disposable, distinct project; no live deployment is touched.
 os.environ['FROTH_PRODUCTION_PROJECT']=PROJECT;m.PROJECT=PROJECT;m.ROOT=target
 m.install(types.SimpleNamespace(state_archive=archive,image_mode='promoted'))
 def query(sql):return m.compose('exec','-T','database','psql','-U','placpassport','-d','placpassport','-Atc',sql).decode().strip()
 assert query("SELECT string_agg(digest,',') FROM tokens")=='keep-inference'
 assert query("SELECT count(*) FROM events WHERE data::jsonb->>'type'='request'")=='0'
 assert query("SELECT count(*) FROM events WHERE id='keep-audit'")=='1'
 assert query("SELECT count(*) FROM resources WHERE kind='worker_registry'")=='0'
 assert query("SELECT count(*) FROM secrets WHERE id='runtime-a'")=='0'
 assert query("SELECT count(*) FROM resources WHERE id='qa-config' AND data::jsonb->>'revision'='12'")=='1'
 assert query("SELECT secret||':'||pending FROM user_mfa")=='qa-enrolled-ciphertext:'
 assert query("SELECT pgp_sym_decrypt(decode(ciphertext,'base64'),'"+master+"') FROM secrets WHERE id='qa-secret'")=='qa-provider-secret'
 m.install(types.SimpleNamespace(state_archive=archive,image_mode='promoted'))

 # Exercise live-state export and the production recovery-backup utility against synthetic state only.
 shutil.copyfile(target/'scripts/aws-production-compose.sh',target/'scripts/contabo-compose.sh')
 (target/'runtime-go').mkdir();shutil.copyfile(ROOT/'runtime-go/go.mod',target/'runtime-go/go.mod')
 import sys
 original_argv=sys.argv;original_euid=os.geteuid
 os.geteuid=lambda:0
 try:
  for script,arguments in [('export-contabo-production-state.py',['--deployment',str(target),'--output-dir',str(WORK/'re-export')]),('backup-aws-production.py',['--output-dir',str(WORK/'recovery')])]:
   spec=importlib.util.spec_from_file_location('fixture_tool',ROOT/'scripts'/script);tool=importlib.util.module_from_spec(spec);spec.loader.exec_module(tool)
   if hasattr(tool,'ROOT'):tool.ROOT=target
   sys.argv=[script,*arguments];tool.main()
 finally:os.geteuid=original_euid;sys.argv=original_argv
 exported=next((WORK/'re-export').glob('*.tgz'))
 verified_state,verified_manifest=m.extract_state(exported,WORK/'verified-export')
 assert json.loads((verified_state/'data/encryption-key.json').read_text())['encryption_key']==master
 assert verified_manifest['images_included'] is True
 backup=next((WORK/'recovery').glob('*.tgz'))
 with tarfile.open(backup) as t:
  names=t.getnames();assert 'froth-aws-recovery/.env' in names and 'froth-aws-recovery/database.dump' in names and 'froth-aws-recovery/certs/ca.key' in names
 print('PASS live exporter, export checksum validation and full private recovery backup on synthetic state',flush=True)
 print('PASS complete installer: promoted images, signed fixture license, encrypted DB restore, fresh TLS, four healthy containers, matched worker revisions, retained inference key/config/MFA, reset sessions/registry/requests, idempotent rerun',flush=True)
except Exception:
 for name in [cp,db]:
  data=subprocess.run(['docker','logs','--tail','12',name],stdout=subprocess.PIPE,stderr=subprocess.STDOUT);print(data.stdout.decode())
 if 'target' in globals():
  print(subprocess.run(['sh',str(target/'scripts/aws-production-compose.sh'),'logs','--tail','15'],stdout=subprocess.PIPE,stderr=subprocess.STDOUT).stdout.decode())
 raise
finally:
 if 'target' in globals():subprocess.run(['sh',str(target/'scripts/aws-production-compose.sh'),'down','-v'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
 for name in [cp,db]:subprocess.run(['docker','rm','-f','-v',name],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
 subprocess.run(['docker','network','rm',net],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
 shutil.rmtree(WORK)
