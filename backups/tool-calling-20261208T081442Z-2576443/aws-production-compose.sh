#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export TEMP_MODE=false
exec docker compose -p "${FROTH_PRODUCTION_PROJECT:-frothai-prod}" -f compose.yaml -f compose.license.yaml -f deploy/aws-production/compose.production.yaml "$@"
