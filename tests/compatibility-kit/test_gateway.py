#!/usr/bin/env python3
"""Portable Froth acceptance checks. Standard-library only; no secrets in reports."""
import argparse
import getpass
import json
import os
from pathlib import Path
import ssl
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs): return None

class Client:
    def __init__(self, base):
        parsed = urllib.parse.urlsplit(base)
        if parsed.scheme != 'https' or not parsed.hostname or parsed.username or parsed.password or parsed.query or parsed.fragment or parsed.path not in ('','/'):
            raise ValueError('Use an HTTPS origin, without /v1, credentials, query or fragment')
        self.base = base.rstrip('/')
        self.opener = urllib.request.build_opener(NoRedirect(), urllib.request.HTTPSHandler(context=ssl.create_default_context()))
    def call(self, method, path, headers=None, body=None):
        raw = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(self.base + path, data=raw, headers={'Content-Type':'application/json', **(headers or {})}, method=method)
        started = time.monotonic()
        try:
            try: response = self.opener.open(request, timeout=90)
            except urllib.error.HTTPError as error: response = error
            with response:
                status = response.code
                raw = response.read(4 * 1024 * 1024)
                try: data = json.loads(raw)
                except (ValueError, UnicodeError): data = None
                return status, data, dict(response.headers), round(time.monotonic()-started,3)
        except (urllib.error.URLError, TimeoutError, OSError):
            return 0, None, {}, round(time.monotonic()-started,3)

def secret(env, label):
    value = os.environ.get(env) or getpass.getpass(label + ': ')
    if not value.strip(): raise ValueError(label + ' is required')
    return value

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--base-url',default='https://frothaigw.placsoft.in')
    parser.add_argument('--auth',action='store_true',help='Prompt for an inference key; authenticate model discovery')
    parser.add_argument('--prompt-id',help='Render this existing imported prompt ID (no provider invocation)')
    parser.add_argument('--variables-file',type=Path,help='JSON object of template variables; never written to report')
    parser.add_argument('--config-id',help='Existing Portkey config source ID')
    parser.add_argument('--model',default='ilmu-v3.1')
    parser.add_argument('--chat',action='store_true',help='Explicitly permit one real model call using synthetic context')
    parser.add_argument('--admin',action='store_true',help='Prompt for a separate Platform API token; read-only management checks')
    parser.add_argument('--import-key',action='store_true',help='Explicitly import the inference key; requires --admin and --service-id')
    parser.add_argument('--service-id',help='Froth provider connection record ID for key import')
    parser.add_argument('--report',type=Path,default=Path('froth-test-report.json'))
    args = parser.parse_args()
    if args.chat and not args.config_id: parser.error('--chat requires --config-id')
    if args.import_key and (not args.admin or not args.service_id): parser.error('--import-key requires --admin and --service-id')
    variables = json.loads(args.variables_file.read_text()) if args.variables_file else {}
    if not isinstance(variables,dict): parser.error('variables-file must contain a JSON object')
    client=Client(args.base_url); results=[]
    def check(name, result, expected, predicate=None):
        status,data,headers,elapsed=result
        ok = status in expected and (predicate(data) if predicate and status in expected else True)
        item={'test':name,'passed':bool(ok),'http_status':status,'elapsed_seconds':elapsed}
        results.append(item)
        print(('PASS' if ok else 'FAIL')+' '+name+' HTTP '+str(status))
        return bool(ok)
    check('portal HTTPS',client.call('GET','/'),{200})
    check('deployment metadata',client.call('GET','/api/deployment'),{200},lambda d:isinstance(d,dict) and d.get('initialized') is True)
    check('models require authentication',client.call('GET','/v1/models'),{401})
    check('management requires authentication',client.call('GET','/api/providers'),{401})
    check('prompt render rejects invalid key',client.call('POST','/v1/prompts/compatibility-nonexistent-prompt/render',{'x-portkey-api-key':'intentionally-invalid-test-key'},{'variables':{}}),{401})
    key=None; rendered=None
    if args.auth or args.prompt_id or args.chat or args.import_key:
        key=secret('FROTH_TEST_API_KEY','Existing imported application inference key')
    if args.admin:
        token=secret('FROTH_TEST_PLATFORM_TOKEN','Personal Platform API token (not inference key)')
        admin_headers={'Authorization':'Bearer '+token}
        for path in ('/api/me','/api/providers','/api/pipelines','/api/prompts','/api/guardrails','/api/keys','/api/workers','/api/events?limit=1','/api/analytics','/api/migrations'):
            check('management '+path,client.call('GET',path,admin_headers),{200},lambda d:isinstance(d,dict))
        contract=client.call('GET','/api/openapi.json',admin_headers)
        check('key import operation documented',contract,{200},lambda d:isinstance(d,dict) and '/api/keys/import' in d.get('paths',{}))
        if args.import_key:
            print('Importing the supplied existing key scoped to the specified connection; no secret is printed.')
            check('administrator key import',client.call('POST','/api/keys/import',admin_headers,{'name':'Compatibility acceptance application','api_key':key,'service_id':args.service_id,'expires_days':365}),{201})
            print('Allowing 5 seconds for worker synchronization.')
            time.sleep(5)
    if key:
        legacy={'x-portkey-api-key':key}
        check('legacy key model discovery',client.call('GET','/v1/models',legacy),{200},lambda d:isinstance(d,dict) and isinstance(d.get('data'),list))
        check('Bearer key model discovery',client.call('GET','/v1/models',{'Authorization':'Bearer '+key}),{200})
        check('inference key cannot administer',client.call('GET','/api/providers',{'Authorization':'Bearer '+key}),{403})
        check('legacy header cannot administer',client.call('GET','/api/providers',legacy),{401})
        if args.prompt_id:
            result=client.call('POST','/v1/prompts/'+urllib.parse.quote(args.prompt_id,safe='')+'/render',legacy,{'variables':variables})
            valid=check('prompt render data.messages envelope',result,{200},lambda d:isinstance(d,dict) and isinstance(d.get('data'),dict) and isinstance(d['data'].get('messages'),list) and bool(d['data']['messages']) and all(isinstance(m,dict) and m.get('role') in ('system','user','assistant') and isinstance(m.get('content'),str) for m in d['data']['messages']))
            if valid: rendered=result[1]['data']['messages']
        if args.chat:
            if args.prompt_id and rendered is None:
                results.append({'test':'chat skipped because requested prompt failed','passed':False,'http_status':0})
                print('FAIL chat not sent because prompt rendering failed')
            else:
                messages=(rendered or [])+[{'role':'system','content':'KB Relevant context:\nThis is synthetic test data. VPN stands for Virtual Private Network.'},{'role':'user','content':'Using the context, expand VPN in one sentence.'}]
                result=client.call('POST','/v1/chat/completions',{**legacy,'x-portkey-config-id':args.config_id},{'model':args.model,'messages':messages,'temperature':0.2,'max_tokens':80,'stream':False})
                check('legacy config chat response',result,{200},lambda d:isinstance(d,dict) and bool(d.get('choices')) and isinstance(d.get('usage'),dict) and bool(d.get('frothai',{}).get('trace_id')))
                if result[0]==200 and isinstance(result[1],dict):
                    data=result[1]; receipt=data.get('frothai',{})
                    trace=receipt.get('trace_id')
                    results[-1]['usage']={k:v for k,v in data.get('usage',{}).items() if k in ('prompt_tokens','completion_tokens','total_tokens') and isinstance(v,(int,float))}
                    if isinstance(trace,str) and len(trace)<=128 and all(c.isalnum() or c in '-_' for c in trace):
                        results[-1]['trace_id']=trace
                        if args.admin:
                            path='/api/events?type=request&trace_id='+urllib.parse.quote(trace,safe='')+'&limit=1'
                            # Telemetry is asynchronous; bounded read-only polling, never repeat inference.
                            for attempt in range(5):
                                event=client.call('GET',path,admin_headers)
                                if event[0]==200 and isinstance(event[1],dict) and event[1].get('items'):break
                                if attempt<4:time.sleep(2)
                            check('chat trace visible in request logs',event,{200},lambda d:isinstance(d,dict) and bool(d.get('items')))
    report={'base_url':client.base,'tests':results,'passed':all(r['passed'] for r in results),'limitations':['Only requested checks ran. No guardrail parity, load/HA failover or full Portkey SDK parity is established.','Provider output, prompts, raw errors and credentials are omitted. One chat call runs only with --chat.']}
    descriptor=os.open(args.report,os.O_WRONLY|os.O_CREAT|os.O_TRUNC,0o600)
    os.fchmod(descriptor,0o600)
    with os.fdopen(descriptor,'w') as output:json.dump(report,output,indent=2)
    print('Report: '+str(args.report))
    return 0 if report['passed'] else 1

if __name__=='__main__':
    try:sys.exit(main())
    except (ValueError,KeyError,OSError):
        print('Unable to complete: check inputs, JSON files, network and report location. No secrets were printed.',file=sys.stderr)
        sys.exit(2)
