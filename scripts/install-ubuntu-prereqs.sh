#!/bin/sh
# Run manually as root on the Ubuntu EC2 instance. Does not change AWS resources.
set -eu
[ "$(id -u)" = 0 ] || { echo 'Run as root on EC2.' >&2; exit 1; }
. /etc/os-release
[ "$ID" = ubuntu ] && [ "$VERSION_ID" = 24.04 ] || { echo 'This installer targets Ubuntu 24.04 LTS.' >&2; exit 1; }
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y ca-certificates curl gnupg openssl python3 debian-keyring debian-archive-keyring apt-transport-https
if ! command -v docker >/dev/null 2>&1; then
 for package in docker.io docker-compose docker-compose-v2 docker-doc podman-docker containerd runc; do
  if dpkg-query -W -f='${Status}' "$package" 2>/dev/null | grep -q 'install ok installed'; then
   echo "Existing package $package needs an operator review before installing Docker CE. Nothing was removed." >&2; exit 1
  fi
 done
 install -m 0755 -d /etc/apt/keyrings
 curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
 chmod a+r /etc/apt/keyrings/docker.asc
 cat > /etc/apt/sources.list.d/docker.sources <<EOF
Types: deb
URIs: https://download.docker.com/linux/ubuntu
Suites: noble
Components: stable
Architectures: $(dpkg --print-architecture)
Signed-By: /etc/apt/keyrings/docker.asc
EOF
 apt-get update
 apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
fi
systemctl enable --now docker
docker compose version >/dev/null || { echo 'Install the Docker Compose plugin before continuing.' >&2; exit 1; }
if ! command -v caddy >/dev/null 2>&1; then
 curl -fsSL https://dl.cloudsmith.io/public/caddy/stable/gpg.key -o /tmp/froth-caddy-signing-key.asc
 gpg --batch --yes --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg /tmp/froth-caddy-signing-key.asc
 rm -f /tmp/froth-caddy-signing-key.asc
 curl -fsSL https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt -o /etc/apt/sources.list.d/caddy-stable.list
 chmod a+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg /etc/apt/sources.list.d/caddy-stable.list
 apt-get update
 apt-get install -y caddy
fi
echo 'Docker/Compose and Caddy installed. Configure the application and hostname before publishing it.'
