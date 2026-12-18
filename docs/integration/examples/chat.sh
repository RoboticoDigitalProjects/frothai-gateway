#!/bin/sh
# Python builds the JSON so messages/aliases cannot break shell JSON quoting.
set -eu
: "${FROTH_BASE_URL:?Set the approved base URL ending in /v1}"
: "${FROTH_API_KEY:?Load a backend-only Froth inference key privately}"
: "${FROTH_MODEL_ALIAS:?Set the approved published alias}"
case "${FROTH_BASE_URL%/}" in */v1) ;; *) echo 'Base URL must end in /v1.' >&2; exit 1;; esac
python3 - <<'PY' | curl --fail-with-body --silent --show-error --max-time 75 \
  "${FROTH_BASE_URL%/}/chat/completions" \
  -H "Authorization: Bearer $FROTH_API_KEY" \
  -H 'Content-Type: application/json' --data-binary @-
import json,os
variables=json.loads(os.environ.get('FROTH_VARIABLES_JSON','{}'))
if not isinstance(variables,dict): raise SystemExit('Variables must be a JSON object.')
print(json.dumps({'model':os.environ['FROTH_MODEL_ALIAS'],'messages':[{'role':'user','content':os.environ.get('FROTH_MESSAGE','Explain a VPN in two sentences.')}],'variables':variables,'max_tokens':150,'temperature':0.3,'stream':False}))
PY
