import json,time
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
class H(BaseHTTPRequestHandler):
 def log_message(self,*a): pass
 def do_GET(self):
  b=b'{"status":"ok","synthetic":true}';self.send_response(200);self.send_header('Content-Length',str(len(b)));self.end_headers();self.wfile.write(b)
 def do_POST(self):
  b=json.loads(self.rfile.read(int(self.headers.get('Content-Length',0))))
  if self.path=='/__extension':
   raw=json.dumps({'allow':True,'request_headers':{'X-Extension-Label':str(b.get('config',{}).get('label','temp'))}}).encode();self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(raw);return
  text=' '.join(str(m.get('content','')) for m in b.get('messages',[]))
  if 'simulate-delay' in text: time.sleep(.5)
  if 'simulate-failure' in text and '/healthy/' not in self.path:
   raw=b'{"error":{"message":"Synthetic provider unavailable"}}';self.send_response(503);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(raw);return
  answer='[Synthetic provider] '+('SECRET_DEMO' if 'output-secret' in text else 'Your request travelled through the FrothAI Go runtime. '+text[-200:])
  if 'output-json' in text: answer='{"ok":true}'
  usage={'prompt_tokens':len(text.split()),'completion_tokens':len(answer.split()),'total_tokens':len(text.split())+len(answer.split())}
  if self.path.endswith('/embeddings'):
   result={'object':'list','model':b.get('model'),'data':[{'object':'embedding','index':0,'embedding':[0.1,0.2,0.3]}],'usage':usage}
  elif self.path.endswith('/messages'):
   result={'id':'msg_demo','type':'message','role':'assistant','model':b.get('model'),'content':[{'type':'text','text':answer}],'stop_reason':'end_turn','usage':{'input_tokens':usage['prompt_tokens'],'output_tokens':usage['completion_tokens']}}
  elif self.path.endswith('/api/chat'):
   result={'model':b.get('model'),'message':{'role':'assistant','content':answer},'done':True,'prompt_eval_count':usage['prompt_tokens'],'eval_count':usage['completion_tokens']}
  else: result={'id':'chatcmpl-demo','object':'chat.completion','created':int(time.time()),'model':b.get('model'),'choices':[{'index':0,'message':{'role':'assistant','content':answer},'finish_reason':'stop'}],'usage':usage}
  raw=json.dumps(result).encode();self.send_response(200);self.send_header('Content-Type','application/json');self.send_header('Content-Length',str(len(raw)));self.end_headers();self.wfile.write(raw)
ThreadingHTTPServer(('0.0.0.0',8080),H).serve_forever()
