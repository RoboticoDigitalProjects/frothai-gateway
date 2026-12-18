#!/bin/sh
# New private CA per production deployment. No public certificate issuance here.
set -eu
cd "$(dirname "$0")/../.."
umask 077
mkdir -p certs
if [ -e certs/ca.crt ] || [ -e certs/ca.key ]; then
 [ -f certs/ca.crt ] && [ -f certs/ca.key ] || { echo 'Incomplete CA; restore its matching files.' >&2; exit 1; }
 for name in control-plane runtime-a runtime-b; do
  [ -f "certs/$name.crt" ] && [ -f "certs/$name.key" ] || { echo 'Incomplete internal certificates; operator review required.' >&2; exit 1; }
  openssl verify -x509_strict -CAfile certs/ca.crt "certs/$name.crt" >/dev/null
  openssl x509 -checkend 604800 -noout -in "certs/$name.crt" >/dev/null
  cert_public=$(openssl x509 -in "certs/$name.crt" -pubkey -noout)
  key_public=$(openssl pkey -in "certs/$name.key" -pubout)
  [ "$cert_public" = "$key_public" ] || { echo 'Internal certificate/private key mismatch.' >&2; exit 1; }
 done
 exit 0
fi
temporary=$(mktemp -d)
trap 'rm -rf "$temporary"' EXIT HUP INT TERM
cat > "$temporary/ca.cnf" <<'CONF'
[req]
prompt=no
distinguished_name=dn
x509_extensions=ca
[dn]
CN=Froth AI Gateway Production Internal CA
O=Froth AI Gateway
[ca]
basicConstraints=critical,CA:TRUE,pathlen:0
keyUsage=critical,keyCertSign,cRLSign
subjectKeyIdentifier=hash
authorityKeyIdentifier=keyid:always
CONF
openssl genrsa -out certs/ca.key 3072 2>/dev/null
openssl req -new -x509 -sha256 -days 3650 -key certs/ca.key -out certs/ca.crt -config "$temporary/ca.cnf"
for name in control-plane runtime-a runtime-b; do
 openssl genrsa -out "certs/$name.key" 2048 2>/dev/null
 openssl req -new -sha256 -key "certs/$name.key" -out "$temporary/$name.csr" -subj "/CN=$name"
 cat > "$temporary/leaf.cnf" <<CONF
[leaf]
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectKeyIdentifier=hash
authorityKeyIdentifier=keyid,issuer
subjectAltName=DNS:$name,DNS:localhost,IP:127.0.0.1,IP:::1
CONF
 openssl x509 -req -sha256 -days 397 -in "$temporary/$name.csr" -CA certs/ca.crt -CAkey certs/ca.key -CAcreateserial -out "certs/$name.crt" -extfile "$temporary/leaf.cnf" -extensions leaf 2>/dev/null
 openssl verify -x509_strict -CAfile certs/ca.crt "certs/$name.crt" >/dev/null
done
chmod 700 certs
chmod 600 certs/*.key
chmod 644 certs/*.crt
