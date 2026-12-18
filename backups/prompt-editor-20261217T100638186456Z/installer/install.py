#!/usr/bin/env python3
"""Patch and rebuild the installed portal source; preserve the current Go release."""
import argparse
import datetime
import fcntl
import json
import os
from pathlib import Path
import shlex
import shutil
import ssl
import subprocess
import sys
import urllib.request

OLD = "if(modal==='prompts'){body.variables=JSON.parse(body.variables);if(body.messages_json)body.messages=JSON.parse(body.messages_json);delete body.messages_json}"
NEW = "if(modal==='prompts')body=promptPayload(form);"
IMPORT = "import {promptPayload} from './prompt-payload.mjs';"
BUILDER = 'node:22-alpine@sha256:0a7108bf6c7bf5de370ffb1a3ed6be93d405b43ff159f681a8d18c0e2bc2e402'


def run(cmd, **kw):
    return subprocess.run([str(x) for x in cmd], check=True, **kw)


def capture(cmd):
    return run(cmd, stdout=subprocess.PIPE, text=True).stdout.strip()


def inspect(name):
    return json.loads(capture(['docker','inspect',name]))[0]


def compose(root, project, files):
    return ['docker','compose','--project-directory',str(root),'-p',project] + [x for f in files for x in ['-f',str(f)]]


def launcher(path, root, command):
    path.write_text('#!/usr/bin/env bash\nset -euo pipefail\ncd '+shlex.quote(str(root))+'\nexec '+shlex.join(command)+' "$@"\n')
    path.chmod(0o700)


def patch_source(text):
    if NEW in text and IMPORT in text:
        return text
    if text.count(OLD) != 1 or "'use client';" not in text:
        raise RuntimeError('Portal save code differs from the reviewed version; stopped before deployment. Share app/page.tsx for review.')
    return text.replace(OLD, NEW).replace("'use client';", "'use client';\n"+IMPORT, 1)


def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--root',default='/opt/froth-deploy/frothai-gateway')
    p.add_argument('--project',default='frothai-prod')
    p.add_argument('--rollback',help='Backup directory printed by this installer')
    args=p.parse_args()
    os.umask(0o077)
    root=Path(args.root).resolve()
    with (root/'.runtime-release.lock').open('w') as lock:
        fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
        if args.rollback:
            backup=Path(args.rollback).resolve()
            before=json.loads((backup/'before.json').read_text())
            if before['root']!=str(root) or before['project']!=args.project:
                raise RuntimeError('Rollback belongs to another deployment')
            command=compose(root,args.project,before['files'])
            run(command+['up','-d','--no-deps','--no-build','--pull','never','--wait','--wait-timeout','180','control-plane'])
            launcher(root/'scripts/production-compose.sh',root,command)
            print('Previous portal restored. Database and workers were not restarted.')
            return
        ids={s:inspect(f'{args.project}-{s}-1') for s in ('control-plane','runtime-a','runtime-b','database')}
        for s, item in ids.items():
            if item['State'].get('Health',{}).get('Status')!='healthy':
                raise RuntimeError(f'{s} is not healthy')
        cp=ids['control-plane']
        labels=cp['Config']['Labels']
        if Path(labels['com.docker.compose.project.working_dir']).resolve()!=root:
            raise RuntimeError('Wrong deployment directory')
        files=labels['com.docker.compose.project.config_files'].split(',')
        if not all(Path(f).is_file() for f in files):
            raise RuntimeError('Active Compose files are missing')
        portal=root/'portal'
        # Previous source-built portal overlays retain their own source snapshot.
        for mount in cp['Mounts']:
            if mount['Destination']=='/portal' and mount['Type']=='bind':
                sibling=Path(mount['Source']).parent/'source/portal'
                if sibling.is_dir():portal=sibling
        page=portal/'app/page.tsx'
        patched=patch_source(page.read_text())
        stamp=datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%S%fZ')
        backup=root/'backups'/f'prompt-editor-{stamp}'
        backup.mkdir(parents=True)
        source=backup/'source'
        shutil.copytree(portal,source/'portal',ignore=shutil.ignore_patterns('node_modules','.next','out','.git','.env*','*.tsbuildinfo','*.log'))
        (source/'portal/app/page.tsx').write_text(patched)
        bundle=Path(__file__).resolve().parent
        (backup/'installer').mkdir()
        for name in ('install.py','prompt-payload.mjs','prompt-payload.test.mjs'):
            shutil.copy2(bundle/name,backup/'installer'/name)
        shutil.copy2(bundle/'prompt-payload.mjs',source/'portal/app/prompt-payload.mjs')
        (source/'portal/tests').mkdir(exist_ok=True)
        shutil.copy2(bundle/'prompt-payload.test.mjs',source/'portal/tests/prompt-payload.test.mjs')
        (source/'Dockerfile').write_text(f'''FROM {BUILDER}
WORKDIR /app
RUN chown node:node /app
USER node
COPY --chown=node:node portal/package*.json ./
RUN npm ci
COPY --chown=node:node portal/ .
RUN node --test tests/prompt-payload.test.mjs && npm run build
''')
        before={'root':str(root),'project':args.project,'files':files,'containers':{s:{'id':i['Id'],'image':i['Image']} for s,i in ids.items()}}
        (backup/'before.json').write_text(json.dumps(before,indent=2))
        for i,f in enumerate(files):shutil.copy2(f,backup/f'compose-{i}.yaml')
        wrapper=root/'scripts/production-compose.sh'
        if wrapper.exists():shutil.copy2(wrapper,backup/'previous-production-compose.sh')
        image=f'frothai-portal-prompt-editor:{stamp}'
        print('Building portal and testing large-history requests. Running services unchanged.',flush=True)
        run(['docker','build','-t',image,str(source)])
        out=backup/'out'
        out.mkdir(mode=0o755)
        cid=capture(['docker','create','--network','none',image])
        try:run(['docker','cp',cid+':/app/out/.',out])
        finally:run(['docker','rm','-v',cid])
        for file in out.rglob('*'):file.chmod(0o755 if file.is_dir() else 0o644)
        if not (out/'index.html').is_file():raise RuntimeError('Portal build output is missing')
        code='\n'.join(f.read_text(errors='ignore') for f in out.rglob('*.js'))
        if 'Message templates must contain at least one message.' not in code:
            raise RuntimeError('Built portal does not contain the fix')
        overlay=backup/'portal.yaml'
        overlay.write_text(json.dumps({'services':{'control-plane':{'volumes':[{'type':'bind','source':str(out),'target':'/portal','read_only':True}]}}},indent=2))
        command=compose(root,args.project,files+[str(overlay)])
        run(command+['config','--quiet'])
        print('Activating portal. Only the control plane restarts briefly.',flush=True)
        try:
            run(command+['up','-d','--no-deps','--no-build','--pull','never','--wait','--wait-timeout','180','control-plane'])
            for s in ('runtime-a','runtime-b','database'):
                if inspect(f'{args.project}-{s}-1')['Id']!=ids[s]['Id']:
                    raise RuntimeError(f'Unexpected replacement of {s}')
            if inspect(f'{args.project}-control-plane-1')['Image']!=cp['Image']:
                raise RuntimeError('Runtime image unexpectedly changed')
            ctx=ssl.create_default_context(cafile=str(root/'certs/ca.crt'))
            for port in (8334,8134,8144):
                with urllib.request.urlopen(f'https://127.0.0.1:{port}/_froth/ready',context=ctx,timeout=15) as r:
                    if json.load(r).get('ready') is not True:raise RuntimeError('Readiness failed')
            launcher(wrapper,root,command)
            (backup/'COMPLETE').write_text('Portal activated; backend image and worker/database containers unchanged.\n')
        except Exception:
            print('Activation failed. Restoring previous portal configuration.',flush=True)
            previous=compose(root,args.project,files)
            run(previous+['up','-d','--no-deps','--no-build','--pull','never','--wait','--wait-timeout','180','control-plane'])
            raise
        print('PASS: editor patched. Current Go image, worker/database containers and Caddy unchanged.')
        print('Hard-refresh the browser, then edit/save/reopen a long imported prompt.')
        print('For Compose operations: bash scripts/production-compose.sh ps')
        print(f'Backup: {backup}')
        print(f'Rollback: python3 {backup / "installer/install.py"} --root {shlex.quote(str(root))} --project {shlex.quote(args.project)} --rollback {shlex.quote(str(backup))}')


if __name__=='__main__':
    try:main()
    except Exception as error:raise SystemExit(f'ERROR: {error}')
