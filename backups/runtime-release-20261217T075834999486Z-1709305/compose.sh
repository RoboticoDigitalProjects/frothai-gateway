#!/usr/bin/env bash
set -euo pipefail
cd /opt/froth-deploy/frothai-gateway
exec docker compose --project-directory /opt/froth-deploy/frothai-gateway -p frothai-prod -f /opt/froth-deploy/frothai-gateway/compose.yaml -f /opt/froth-deploy/frothai-gateway/compose.license.yaml -f /opt/froth-deploy/frothai-gateway/deploy/aws-production/compose.production.yaml -f /opt/froth-deploy/frothai-gateway/backups/runtime-release-20261217T075834999486Z-1709305/release.yaml "$@"
