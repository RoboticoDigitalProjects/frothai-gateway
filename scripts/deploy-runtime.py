#!/usr/bin/env python3
"""Build and roll out Go-only releases using the running Compose configuration."""
import argparse
import datetime
import fcntl
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import time

SERVICES = ('control-plane', 'runtime-a', 'runtime-b')
BUILDER = 'golang:1.26-alpine@sha256:27f2d3b83cfc5803c8078f8e730af0f7c431bf067afaec8f60a36fb763187cba'


def run(args, **kw):
    return subprocess.run([str(x) for x in args], check=True, **kw)


def capture(args):
    return run(args, stdout=subprocess.PIPE, text=True).stdout.strip()


def inspect(name):
    return json.loads(capture(['docker', 'inspect', name]))[0]


def compose(project, root, files):
    command = ['docker', 'compose', '--project-directory', str(root), '-p', project]
    for file in files:
        command += ['-f', str(file)]
    return command


def write_launcher(path, root, command):
    path.write_text('#!/usr/bin/env bash\nset -euo pipefail\ncd ' + shlex.quote(str(root)) + '\nexec ' + shlex.join(command) + ' "$@"\n')
    path.chmod(0o700)


def verify(project, root, expected=None):
    receipts = []
    for service, port in zip(SERVICES, (8334, 8134, 8144)):
        container = inspect(f'{project}-{service}-1')
        if container['State'].get('Health', {}).get('Status') != 'healthy':
            raise RuntimeError(f'{service} is not healthy')
        if expected and container['Image'] != expected:
            raise RuntimeError(f'{service} has the wrong image')
        receipt = json.loads(capture(['curl', '--fail', '--silent', '--show-error',
            '--max-time', '15', '--cacert', str(root / 'certs/ca.crt'),
            f'https://127.0.0.1:{port}/_froth/ready']))
        if receipt.get('ready') is not True:
            raise RuntimeError(f'{service} is not ready')
        receipts.append(receipt)
    revisions = [r.get('revision') for r in receipts[1:]]
    if not revisions[0] or len(set(revisions)) != 1:
        raise RuntimeError('Worker revisions do not match')
    return receipts


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', default='/opt/froth-deploy/frothai-gateway')
    parser.add_argument('--project', default='frothai-prod')
    parser.add_argument('--source', help='Complete runtime-go directory; never a partial set of files')
    parser.add_argument('--apply', action='store_true', help='Roll out after building; otherwise build only')
    parser.add_argument('--rollback', help='Release directory printed by a previous run')
    args = parser.parse_args()
    os.umask(0o077)
    root = Path(args.root).resolve()
    with open(root / '.runtime-release.lock', 'w') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        os.chdir(root)
        if args.rollback:
            release = Path(args.rollback).resolve()
            manifest = json.loads((release / 'manifest.json').read_text())
            if manifest['root'] != str(root) or manifest['project'] != args.project:
                raise RuntimeError('Rollback belongs to another deployment')
            previous = compose(args.project, root, manifest['files'])
            # Explicit immutable image override avoids mutable tag rollback mistakes.
            previous += ['-f', str(release / 'rollback.yaml')]
            for service in SERVICES:
                run(previous + ['up', '-d', '--no-deps', '--no-build', '--pull', 'never',
                                '--wait', '--wait-timeout', '180', service])
            verify(args.project, root)
            write_launcher(root / 'scripts/production-compose.sh', root, previous)
            print('Rollback ready. Database was not restored. Use the Compose files shown in container labels.')
            return
        live = inspect(f'{args.project}-control-plane-1')
        labels = live['Config']['Labels']
        if Path(labels['com.docker.compose.project.working_dir']).resolve() != root:
            raise RuntimeError('Deployment directory does not match running containers')
        files = labels['com.docker.compose.project.config_files'].split(',')
        if not files or not all(Path(p).is_file() for p in files):
            raise RuntimeError('Running Compose files are unavailable')
        verify(args.project, root)
        source = Path(args.source).resolve() if args.source else root / 'runtime-go'
        for required in ('go.mod', 'go.sum', 'main.go', 'tool_calling.go'):
            if not (source / required).is_file():
                raise RuntimeError(f'Complete source required: missing {required}')
        stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%S%fZ')
        release = root / 'backups' / f'runtime-release-{stamp}-{os.getpid()}'
        release.mkdir(parents=True)
        print(f'Release and rollback directory: {release}', flush=True)
        old_images = {s: inspect(f'{args.project}-{s}-1')['Image'] for s in SERVICES}
        rollback = {'services': {}}
        for service, image_id in old_images.items():
            tag = f'frothai-runtime-rollback:{stamp}-{os.getpid()}-{service}'
            run(['docker', 'image', 'tag', image_id, tag])
            rollback['services'][service] = {'image': tag}
        (release / 'rollback.yaml').write_text(json.dumps(rollback, indent=2))
        (release / 'manifest.json').write_text(json.dumps({
            'root': str(root), 'project': args.project, 'files': files,
            'previous_images': old_images}, indent=2))
        shutil.copytree(source, release / 'runtime-go', symlinks=False)
        shutil.copytree(root / 'runtime-go', release / 'previous-runtime-go', symlinks=False)
        for index, file in enumerate(files):
            shutil.copy2(file, release / f'compose-{index}.yaml')
        base = f'frothai-runtime-base:{stamp}-{os.getpid()}'
        run(['docker', 'image', 'tag', live['Image'], base])
        dockerfile = f'''ARG RUNTIME_BASE
    FROM {BUILDER} AS build
    WORKDIR /src
    COPY runtime-go/ ./
    RUN go test -mod=readonly ./... && go vet -mod=readonly ./... && CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags='-s -w' -o /gateway .
    FROM ${{RUNTIME_BASE}}
    COPY --from=build --chown=65532:65532 /gateway /usr/local/bin/frothai-gateway
    '''
        (release / 'Dockerfile').write_text(dockerfile)
        candidate = f'frothai-production-gateway:runtime-{stamp}-{os.getpid()}'
        run(['docker', 'build', '--build-arg', f'RUNTIME_BASE={base}', '-t', candidate, str(release)])
        expected = capture(['docker', 'image', 'inspect', candidate, '--format', '{{.Id}}'])
        override = release / 'release.yaml'
        override.write_text(json.dumps({'services': {s: {'image': candidate} for s in SERVICES}}, indent=2))
        command = compose(args.project, root, files + [str(override)])
        launcher = release / 'compose.sh'
        write_launcher(launcher, root, command)
        run(command + ['config', '--quiet'])
        if not args.apply:
            print('Build/tests passed. Nothing deployed. Re-run with --apply to build and deploy.')
            return
        with (release / 'database.dump').open('wb') as output:
            run(['docker', 'exec', f'{args.project}-database-1', 'sh', '-ec',
                 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc'], stdout=output)
        if not (release / 'database.dump').stat().st_size:
            raise RuntimeError('Database backup is empty')
        print('Starting sequential rollout; brief interruptions are possible.', flush=True)
        try:
            for service in SERVICES:
                run(command + ['up', '-d', '--no-deps', '--no-build', '--pull', 'never',
                               '--wait', '--wait-timeout', '180', service])
            for attempt in range(12):
                try:
                    receipts = verify(args.project, root, expected)
                    break
                except (RuntimeError, subprocess.CalledProcessError):
                    if attempt == 11:
                        raise
                    time.sleep(5)
            (release / 'readiness.json').write_text(json.dumps(receipts, indent=2))
        except Exception:
            print(f'ROLLOUT FAILED. Manual rollback: python3 {Path(__file__).resolve()} --root {shlex.quote(str(root))} --project {shlex.quote(args.project)} --rollback {shlex.quote(str(release))}', file=sys.stderr)
            raise
        shutil.copy2(launcher, root / 'scripts/production-compose.sh')
        print('PASS: all three components healthy; worker revisions match. Run functional acceptance now.')
        print('For future Compose operations: bash scripts/production-compose.sh ps')
        print(f'Rollback: python3 {Path(__file__).resolve()} --rollback {release}')


if __name__ == '__main__':
    try:
        main()
    except Exception as error:
        print(f'ERROR: {error}', file=sys.stderr)
        sys.exit(1)

