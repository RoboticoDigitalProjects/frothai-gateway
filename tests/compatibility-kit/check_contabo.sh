#!/usr/bin/env bash
# Read-only local Contabo health checks. No restart, import or configuration writes.
set -Eeuo pipefail
cd /opt/froth-deploy/frothai-gateway
bash scripts/contabo-compose.sh ps
report=$(mktemp -d)
trap 'rm -r "$report"' EXIT
for port in 8334 8134 8144; do
  curl --fail --silent --show-error --connect-timeout 5 --max-time 15 \
    --cacert certs/ca.crt "https://127.0.0.1:$port/_froth/ready" > "$report/$port.json"
done
python3 - "$report" <<'PY'
import json,sys
from pathlib import Path
p=Path(sys.argv[1]);revisions=[]
for port,role in [(8334,'control-plane'),(8134,'data-plane'),(8144,'data-plane')]:
 d=json.loads((p/f'{port}.json').read_text())
 if d.get('ready') is not True or d.get('role')!=role:raise SystemExit(f'FAIL readiness {port}')
 print(f'PASS {role} on {port}')
 if role=='data-plane':
  revisions.append(d.get('revision'))
  print('Telemetry pending:',d.get('telemetry_pending'),'dropped:',d.get('telemetry_dropped'),'spool errors:',d.get('telemetry_spool_errors'))
  if d.get('telemetry_dropped',0) or d.get('telemetry_spool_errors',0):raise SystemExit('FAIL telemetry loss/spool error reported')
if not revisions[0] or revisions[0]!=revisions[1]:raise SystemExit('FAIL worker revisions differ')
print('PASS worker revisions match. This checks readiness, not failure recovery under load.')
PY
