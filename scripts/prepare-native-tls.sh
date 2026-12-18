#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
compose_project=${COMPOSE_PROJECT_NAME:-frothai-ai}
for pair in 'control-plane cp' 'runtime-a a' 'runtime-b b'; do
 set -- $pair
 source_name=$1
 destination="${compose_project}_tls-$2"
 docker volume create "$destination" >/dev/null
 docker run --rm --network none --security-opt no-new-privileges --cap-drop ALL --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add FOWNER \
  -v "$PWD/certs/$source_name.crt:/source/server.crt:ro,z" \
  -v "$PWD/certs/$source_name.key:/source/server.key:ro,z" \
  -v "$PWD/certs/ca.crt:/source/ca.crt:ro,z" -v "$destination:/tls" \
  alpine:3.23@sha256:ff7f0c727dd796aa36787bfcd9a64bf35a6ce72a73451b3359fde849b6703d63 \
  sh -c 'cp /source/server.crt /source/server.key /source/ca.crt /tls/ && chown -R 65532:65532 /tls && chmod 700 /tls && chmod 600 /tls/server.key && chmod 644 /tls/server.crt /tls/ca.crt'
done
