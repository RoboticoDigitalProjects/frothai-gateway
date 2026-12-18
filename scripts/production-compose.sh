#!/usr/bin/env bash
set -euo pipefail
cd /opt/froth-deploy/frothai-gateway
exec docker compose --project-directory /opt/froth-deploy/frothai-gateway -p frothai-prod -f /opt/froth-deploy/frothai-gateway/compose.yaml -f /opt/froth-deploy/frothai-gateway/compose.license.yaml -f /opt/froth-deploy/frothai-gateway/deploy/aws-production/compose.production.yaml -f /opt/froth-deploy/frothai-gateway/backups/runtime-release-20261217T081407508700Z-1723432/release.yaml -f /opt/froth-deploy/frothai-gateway/backups/prompt-editor-20261217T100638186456Z/portal.yaml "$@"
