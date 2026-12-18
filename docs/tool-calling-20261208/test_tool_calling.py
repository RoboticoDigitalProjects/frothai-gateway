#!/usr/bin/env python3
"""Test detect_intent then an application-supplied tool result. Never execute model-generated functions."""
import argparse,getpass,json,os,ssl,time,urllib.request,urllib.error
from pathlib import Path
TOOLS=[{'type':'function','function':{'name':'detect_intent','description':'Classify the user query intent','parameters':{'type':'object','properties':{'intent':{'type':'string','enum':['comparison','general']},'entities':{'type':'array','items':{'type':'string'}}},'required':['intent','entities']}}}]
PAYLOAD={'model':'ilmu-v3.1','messages':[{'role':'user','content':'compare prepaid vs postpaid'}],'tools':TOOLS,'tool_choice':{'type':'function','function':{'name':'detect_intent'}},'max_tokens':180,'temperature':0.2}
def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--base-url',default='https://frothaigw.roboticodigital.com');p.add_argument('--config-id',default='pc-crm-co-951e30');p.add_argument('--report',type=Path,default=Path('tool-calling-test-results.json'));p.add_argument('--stream',action='store_true',help='Additionally make one buffered-SSE tool-call request');a=p.parse_args()
 from urllib.parse import urlsplit
 u=urlsplit(a.base_url)
 if u.scheme!='https' or not u.hostname or u.username or u.password or u.path not in ('','/') or u.query or u.fragment:raise SystemExit('Use the HTTPS origin without /v1, credentials or query parameters')
 key=os.environ.get('FROTH_TEST_API_KEY') or getpass.getpass('Existing gateway application API key (hidden): ')
 if not key:raise SystemExit('An inference key is required')
 results=[]
 def call(payload):
  request=urllib.request.Request(a.base_url.rstrip('/')+'/v1/chat/completions',data=json.dumps(payload).encode(),headers={'Content-Type':'application/json','x-portkey-api-key':key,'x-portkey-config-id':a.config_id},method='POST')
  start=time.monotonic()
  try:r=urllib.request.urlopen(request,context=ssl.create_default_context(),timeout=90)
  except urllib.error.HTTPError as e:r=e
  with r:return r.status,r.read(2*1024*1024),round(time.monotonic()-start,3)
 def json_call(name,payload):
  code,raw,elapsed=call(payload)
  try:body=json.loads(raw)
  except ValueError:body={}
  result={'test':name,'http':code,'seconds':elapsed,'passed':code==200};results.append(result)
  if code!=200:
   print('FAIL',name,'HTTP',code)
   print({400:'Check config enablement, request validation and upstream tool support.',401:'Check application API key.',403:'Check key scope or guardrail decision.',404:'Check config ID and enabled state.',502:'Check provider tool-choice support and gateway trace.'}.get(code,'Inspect the request trace.'))
   return None
  result['trace_id']=body.get('frothai',{}).get('trace_id');result['usage']=body.get('usage',{})
  return body
 body=json_call('forced detect_intent',PAYLOAD)
 if body:
  try:
   choice=body['choices'][0];message=choice['message'];calls=message['tool_calls'];assert calls and choice['finish_reason']=='tool_calls'
   for c in calls:
    assert c['function']['name']=='detect_intent' and c.get('id');args=json.loads(c['function']['arguments']);assert isinstance(args,dict) and args.get('intent')=='comparison' and isinstance(args.get('entities'),list) and all(isinstance(v,str) for v in args['entities'])
   results[-1]['tool_call_count']=len(calls);results[-1]['classification']='comparison'
   print('PASS function call, arguments, usage and trace received')
   # This example returns a fixed, synthetic function result. Real application
   # code must validate arguments and dispatch only an explicitly allowlisted tool.
   second={**PAYLOAD,'messages':PAYLOAD['messages']+[message]+[{'role':'tool','tool_call_id':c['id'],'content':json.dumps({'intent':'comparison','entities':['prepaid','postpaid']})} for c in calls],'tool_choice':'none','max_tokens':100}
   answer=json_call('tool result to final answer',second)
   if answer:
    assert isinstance(answer['choices'][0]['message'].get('content'),str);print('PASS final answer after tool results')
  except (KeyError,TypeError,ValueError,AssertionError):results[-1]['passed']=False;print('FAIL malformed tool-call or final-answer contract; raw content omitted')
 if a.stream and results and all(x['passed'] for x in results):
  code,raw,elapsed=call({**PAYLOAD,'stream':True,'stream_options':{'include_usage':True}});chunks=[]
  try:
   chunks=[json.loads(line[6:]) for line in raw.decode().splitlines() if line.startswith('data: ') and line!='data: [DONE]']
   has_calls=any(c.get('delta',{}).get('tool_calls') for ch in chunks for c in ch.get('choices',[]));finish=any(c.get('finish_reason')=='tool_calls' for ch in chunks for c in ch.get('choices',[]));ok=code==200 and has_calls and finish and b'data: [DONE]' in raw
  except (ValueError,UnicodeError):ok=False
  results.append({'test':'buffered SSE function call','http':code,'seconds':elapsed,'passed':ok});print('PASS' if ok else 'FAIL','buffered SSE')
 report={'base_url':a.base_url,'config_id':a.config_id,'checks':results,'passed':bool(results) and all(x['passed'] for x in results),'raw_prompts_outputs_and_keys_omitted':True}
 fd=os.open(a.report,os.O_WRONLY|os.O_CREAT|os.O_TRUNC,0o600)
 with os.fdopen(fd,'w') as f:json.dump(report,f,indent=2)
 print('Report:',a.report);return 0 if report['passed'] else 1
if __name__=='__main__':
 try:raise SystemExit(main())
 except (urllib.error.URLError,TimeoutError):raise SystemExit('Network/TLS timeout; no API key printed.')
