"""Migration boundary checks; run with python3 -m unittest discover -s tests/deployment -v."""
import base64,datetime,hashlib,importlib.util,io,json,subprocess,tarfile,tempfile,unittest
from pathlib import Path
ROOT=Path(__file__).resolve().parents[2]
def module(name,path):
 spec=importlib.util.spec_from_file_location(name,ROOT/path);m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m);return m
install=module('installer','scripts/install-aws-production.py')
publish=module('publisher','scripts/publish-aws-production.py')
class MigrationTests(unittest.TestCase):
 def archive(self,path,files,symlink=False):
  with tarfile.open(path,'w:gz') as t:
   for name,value in files.items():
    info=tarfile.TarInfo(name);data=value.encode();info.size=len(data)
    if symlink:info.type=tarfile.SYMTYPE;info.linkname='/etc/passwd';info.size=0
    t.addfile(info,None if symlink else io.BytesIO(data))
 def valid(self):
  files={'manifest.json':json.dumps({'format':1,'kind':'froth-contabo-production-state'}),'data/encryption-key.json':'{}'}
  files['SHA256SUMS']=''.join(hashlib.sha256(v.encode()).hexdigest()+'  '+n+'\n' for n,v in files.items())
  return {'froth-production-state/'+k:v for k,v in files.items()}
 def test_valid_state_checksums(self):
  with tempfile.TemporaryDirectory() as d:
   p=Path(d);self.archive(p/'state.tgz',self.valid());state,manifest=install.extract_state(p/'state.tgz',p/'out');self.assertEqual(manifest['format'],1)
 def test_reject_path_traversal(self):
  with tempfile.TemporaryDirectory() as d:
   p=Path(d);self.archive(p/'s.tgz',{'froth-production-state/../../escape':'bad'})
   with self.assertRaises(install.InstallError):install.extract_state(p/'s.tgz',p/'out')
 def test_reject_symlink(self):
  with tempfile.TemporaryDirectory() as d:
   p=Path(d);self.archive(p/'s.tgz',{'froth-production-state/link':''},True)
   with self.assertRaises(install.InstallError):install.extract_state(p/'s.tgz',p/'out')
 def test_reject_tamper(self):
  with tempfile.TemporaryDirectory() as d:
   p=Path(d);files=self.valid();files['froth-production-state/data/encryption-key.json']='tampered';self.archive(p/'s.tgz',files)
   with self.assertRaises(install.InstallError):install.extract_state(p/'s.tgz',p/'out')
 def test_reject_old_mac_archive(self):
  with tempfile.TemporaryDirectory() as d:
   p=Path(d);self.archive(p/'s.tgz',{'frothai-gateway/.env':'OLD'})
   with self.assertRaises(install.InstallError):install.extract_state(p/'s.tgz',p/'out')
 def test_unlisted_file(self):
  with tempfile.TemporaryDirectory() as d:
   p=Path(d);files=self.valid();files['froth-production-state/unlisted']='bad';self.archive(p/'s.tgz',files)
   with self.assertRaises(install.InstallError):install.extract_state(p/'s.tgz',p/'out')
 def test_public_routes_preserve_v1_and_verify_tls(self):
  text=publish.render('gateway.example.com');self.assertIn('@inference path /v1 /v1/*',text);self.assertNotIn('strip_prefix',text);self.assertIn('tls_trust_pool file',text);self.assertNotIn('tls_insecure_skip_verify',text);self.assertIn('lb_policy round_robin',text);self.assertNotIn('lb_try_duration',text)
 def test_cloudflare_mode_explicit(self):
  self.assertNotIn('tls /etc/caddy/froth-origin',publish.render('gateway.example.com'));self.assertIn('tls /etc/caddy/froth-origin',publish.render('gateway.example.com',True))
 def test_no_multiline_master(self):
  with self.assertRaises(install.InstallError):install.dotenv_value('secret\nINJECT=x')
 def test_licensing_verifies_signature_and_expiry(self):
  with tempfile.TemporaryDirectory() as d:
   p=Path(d);license_path=p/'config/license';license_path.mkdir(parents=True)
   subprocess.run(['openssl','genpkey','-algorithm','ED25519','-out',str(p/'private')],check=True,stderr=subprocess.DEVNULL)
   public=subprocess.check_output(['openssl','pkey','-in',str(p/'private'),'-pubout','-outform','DER'])[-32:];(license_path/'public.key').write_text(base64.b64encode(public).decode())
   now=datetime.datetime.now(datetime.timezone.utc);claims={'version':1,'product':'FrothAI Gateway','customer':'TEST ONLY','license_id':'test','issued_at':now.isoformat(),'not_before':(now-datetime.timedelta(days=1)).isoformat(),'expires_at':(now+datetime.timedelta(days=30)).isoformat()}
   def sign():
    payload=json.dumps(claims).encode();(p/'payload').write_bytes(payload);sig=subprocess.check_output(['openssl','pkeyutl','-sign','-inkey',str(p/'private'),'-rawin','-in',str(p/'payload')]);(license_path/'license.json').write_text(json.dumps({'payload':base64.b64encode(payload).decode(),'signature':base64.b64encode(sig).decode()}))
   sign();install.verify_license(p)
   claims['expires_at']=(now-datetime.timedelta(hours=1)).isoformat();sign()
   with self.assertRaises(install.InstallError):install.verify_license(p)
   claims['expires_at']=(now+datetime.timedelta(days=400)).isoformat();sign()
   with self.assertRaises(install.InstallError):install.verify_license(p)
if __name__=='__main__':unittest.main()
