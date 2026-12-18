import importlib.util
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

spec=importlib.util.spec_from_file_location('kit',Path(__file__).with_name('test_gateway.py'))
kit=importlib.util.module_from_spec(spec);spec.loader.exec_module(kit)

class KitTests(unittest.TestCase):
 def run_kit(self,args,response):
  with tempfile.TemporaryDirectory() as folder:
   report=Path(folder)/'report.json'
   with patch.object(sys,'argv',['test_gateway.py','--report',str(report)]+args),patch.object(kit.Client,'call',side_effect=response),patch.object(kit,'secret',return_value='private-key'):
    code=kit.main()
   text=report.read_text()
   self.assertNotIn('private-key',text)
   return code,text
 def public_response(self,method,path,headers=None,body=None):
  if path=='/':return 200,None,{},0.01
  if path=='/api/deployment':return 200,{'initialized':True},{},0.01
  return 401,{'error':{'message':'not retained'}},{},0.01
 def test_public_success(self):
  self.assertEqual(self.run_kit([],self.public_response)[0],0)
 def test_network_failure_is_failure(self):
  self.assertEqual(self.run_kit([],lambda *a,**k:(0,None,{},0))[0],1)
 def test_failed_render_never_sends_chat(self):
  calls=[]
  def response(method,path,headers=None,body=None):
   calls.append(path)
   if path=='/v1/models' and headers:return 200,{'data':[]},{},0
   if path=='/api/providers' and headers and 'Authorization' in headers:return 403,{}, {},0
   return self.public_response(method,path,headers,body)
  code,text=self.run_kit(['--auth','--prompt-id','missing','--config-id','config','--chat'],response)
  self.assertEqual(code,1)
  self.assertNotIn('/v1/chat/completions',calls)

if __name__=='__main__':unittest.main()
