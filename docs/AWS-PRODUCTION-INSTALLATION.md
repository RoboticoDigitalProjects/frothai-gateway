# Froth AI Gateway — AWS production installation

Release 2026-12-05 · Ubuntu 24.04 LTS · manual installation · promote Contabo preproduction

## 1. Use this release, not the old AWS snapshot

Your environments are now: **Mac = development; Contabo = preproduction; AWS = production.** Keep Contabo running. The older AWS package contains an older Mac snapshot; do not install or restore its environment/data into production.

This release separates application files from confidential migration data:

| Artifact | Purpose | Handling |
| --- | --- | --- |
| `frothai-aws-production-20261205.tgz` and `.sha256` | Installer, source, configuration template, manual and tests | Contains no application database, provider keys, license or private certificates |
| `froth-contabo-production-state-TIMESTAMP.tgz` and `.sha256` | Export made from the running Contabo system | **Private:** contains the database, decryption key, license, uploaded branding and, by default, exact running images |

The default installation loads the exact running Contabo gateway/database images. It does not silently replace them with the newer local frontend. The release source supports a native rebuild if EC2 has a different CPU architecture; that becomes a new release candidate and must repeat preproduction acceptance before application cutover. A host source-file fingerprint in the export is informational; the promoted Docker image IDs identify the actual running artifacts.

The install is for an **empty production deployment**. It refuses an existing environment file, existing production project/volumes or a database containing tables. It never deletes a database to make a restore succeed.

## 2. Architecture

```text
Applications / browser
          |
    HTTPS :443
          |
  Caddy on Ubuntu host
       /        \
 /v1/*          Portal and /api/*
 round robin          |
 Worker A        Control plane / Admin API
 Worker B             |
       \---------- PostgreSQL
```

Four core containers: `database`, `control-plane`, `runtime-a`, `runtime-b`. No NGINX. Caddy is a host service, handles public TLS, and balances inference across the two Go workers. Worker requests retain their `/v1` path. Internal HTTPS readiness checks remove unhealthy workers from rotation. No automatic POST replay is configured.

| Component | Host binding | Internet exposure |
| --- | --- | --- |
| Caddy | TCP 80/443; optional UDP 443 | Public ingress only |
| Control plane | `127.0.0.1:8334` HTTPS | Via Caddy only |
| Worker A | `127.0.0.1:8134` HTTPS | Via Caddy only |
| Worker B | `127.0.0.1:8144` HTTPS | Via Caddy only |
| PostgreSQL | Docker network, 5432 | No host binding |

Two workers on one VM tolerate a worker process failure; this is **not VM-level HA**. Host, database or availability-zone failure still affects the entire installation. A later multi-VM design needs redundant ingress and database failover/backups, not only additional workers.

## 3. Before you begin

Ask AWS infrastructure to confirm:

- Ubuntu 24.04 EC2, working SSM shell, sudo/root access, correct UTC time and sufficient disk. Allow space for compressed export, extracted images, loaded Docker images, live DB and backups; exports can be several GB. Inspect free space with `df -h`.
- EC2 architecture using `uname -m`. Contabo exports are usually AMD64; compare with the export manifest. Do not force an incompatible image to run.
- A stable public/Elastic IP or an approved ingress path. The instance's `10.3.0.60` address is private; public DNS cannot route Internet clients to it directly.
- An approved production DNS name; examples below use **frothaigw.com**. Verify ownership, A record and any AAAA record. Do not retain a stale IPv6 record.
- Security group allows TCP 80 and 443 for the intended audience. Do not open 5432, 8334, 8134 or 8144. SSH is not required when using SSM. Optional HTTP/3 needs UDP 443.
- Outbound access for Docker/Caddy packages, container images, certificate issuance and your model providers. Verify EC2 can reach ILMU and any private/self-hosted models; Contabo connectivity does not prove AWS connectivity.
- Docker network `172.29.60.0/24` does not overlap the VPC, VPN or another Docker network. If it overlaps, export `FROTH_SUBNET`, `FROTH_GATEWAY` and `FROTH_TRUSTED_PROXY_CIDRS` consistently in the EC2 shell **before installation**. The installer persists them in `.env` for subsequent operations. Defaults trust only this host bridge and loopback.

Official references: [Docker on Ubuntu](https://docs.docker.com/engine/install/ubuntu/), [Caddy installation](https://caddyserver.com/docs/install), [EC2 public/private addressing](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/using-instance-addressing.html).

## 4. Export live Contabo data

On your Mac, extract this source release into a new folder. Copy **only the exporter** to Contabo first. Run these from the extracted `frothai-gateway` folder:

```bash
scp scripts/export-contabo-production-state.py root@46.250.228.210:/root/export-contabo-production-state.py
```

On Contabo, as root:

```bash
python3 /root/export-contabo-production-state.py \
  --deployment /opt/froth-deploy/frothai-gateway \
  --output-dir /opt/froth-exports
```

Pause administrative edits and branding uploads during export. Inference can continue. The exporter takes a transactionally consistent PostgreSQL snapshot and checks all four containers are healthy. Branding files are copied separately, so avoid changing branding until export finishes. It does not stop or alter Contabo services. Images are included by default; do not use `--without-images` unless you explicitly intend to rebuild and revalidate.

It prints the exact timestamped archive name. Back on the Mac, substitute that name:

```bash
mkdir -p ~/froth-aws-transfer
chmod 700 ~/froth-aws-transfer
scp root@46.250.228.210:/opt/froth-exports/froth-contabo-production-state-TIMESTAMP.tgz ~/froth-aws-transfer/
scp root@46.250.228.210:/opt/froth-exports/froth-contabo-production-state-TIMESTAMP.tgz.sha256 ~/froth-aws-transfer/
cd ~/froth-aws-transfer
shasum -a 256 -c froth-contabo-production-state-TIMESTAMP.tgz.sha256
```

The private export contains enough information to decrypt provider credentials. Transfer it only through your approved private channel. Do not email it, commit it to Git or upload it to a public bucket. A checksum detects transfer corruption; obtain the checksum through your trusted transfer channel.

## 5. Upload to EC2

Ask AWS infrastructure to place these four files in **`/opt/froth-incoming`**:

1. `frothai-aws-production-20261205.tgz`
2. `frothai-aws-production-20261205.tgz.sha256`
3. The new Contabo state `.tgz`
4. Its `.sha256`

Use your approved private S3/SSM/file-transfer process. Your SSM shell access does not imply SCP or port-forwarding permission; neither is needed for this installer. No new public transfer port is required. Keep the incoming folder root-owned and private.

Open your normal SSM shell from the Mac:

```bash
aws sso login --profile pritish/dev
aws ssm start-session --target i-04c26455e1492c559 --region ap-south-1 --profile pritish/dev
```

Then on EC2:

```bash
sudo -i
chmod 700 /opt/froth-incoming
cd /opt/froth-incoming
sha256sum -c frothai-aws-production-20261205.tgz.sha256
sha256sum -c froth-contabo-production-state-TIMESTAMP.tgz.sha256
mkdir -p /opt/froth-production
chmod 700 /opt/froth-production
tar -xzf frothai-aws-production-20261205.tgz -C /opt/froth-production
cd /opt/froth-production/frothai-gateway
sha256sum -c SHA256SUMS
```

Use the new `/opt/froth-production` location. Do not extract over an older deployment or copy its `.env`. If an old AWS application is already running on the same ports, the installer stops and asks for operator review; do not remove its volumes without checking their contents.

## 6. Install prerequisites and restore

All commands in the remaining sections run **on EC2 as root**, from `/opt/froth-production/frothai-gateway`.

```bash
bash scripts/install-ubuntu-prereqs.sh
python3 scripts/install-aws-production.py preflight
python3 scripts/install-aws-production.py install \
  --state-archive /opt/froth-incoming/froth-contabo-production-state-TIMESTAMP.tgz
```

The prerequisite script uses Docker's Ubuntu repository and Caddy's package repository. Existing conflicting container packages require operator review; nothing is uninstalled automatically. Caddy's package may start its default welcome page; the Froth portal/inference are not published until section 8. If this VM already serves another application, have infrastructure review its existing Caddy setup first.

Installation performs these steps:

1. Verify archive checksums, safe archive paths and the signed, currently valid license.
2. Generate fresh production DB passwords and control-plane/worker authentication tokens.
3. Preserve the original credential-encryption key as `ENCRYPTION_KEY`, so encrypted provider keys and enrolled MFA still work. Never replace it with a new random value.
4. Load exact running images from Contabo. Generate a new production-internal CA and three service certificates, and populate private Docker TLS volumes.
5. Restore the PostgreSQL dump into an empty, separately named `frothai-prod` project. Verify provider secrets decrypt without printing them.
6. Remove preproduction sessions, platform tokens, pending invitations/MFA enrollments, worker registration/health, request events, caches and quota counters. Preserve administrative audit history and add a migration audit event.
7. Restore uploaded branding and start all four containers. Verify the control plane is initialized and both workers are ready with matching configuration revisions over verified HTTPS.

Preserved: users/password hashes/roles and grants, completed MFA enrollment/recovery material, company/settings, provider credentials, connections/models, imported source IDs, configurations, prompts, guardrails, application inference-key hashes including revocation state, license and branding.

A copied enrolled authenticator keeps working; users do not need to enroll again. Portal and platform-API sessions are deliberately invalidated, so administrators sign in again. Existing inference keys continue to work within their existing scopes. The enabled `pc-kb-que-2ad49a` configuration and its cache-off migration resolution come from the **live export**, not an old Mac snapshot. Other unresolved/disabled imports remain disabled.

If architecture differs, the default install refuses. The explicit alternative is:

```bash
python3 scripts/install-aws-production.py install \
  --state-archive /opt/froth-incoming/froth-contabo-production-state-TIMESTAMP.tgz \
  --image-mode build
```

This builds the packaged source on EC2. It is a different artifact from the currently running Contabo images. Deploy/test that source in preproduction or a staging clone and repeat the developer/admin acceptance checklist before allowing production applications to use it. Internet access to pinned build images/package dependencies is needed.

Do not run `setup.sh`, `restore-aws-data.sh`, `aws-compose.sh` or the old Mac migration package for this installation. Always use the **production** wrapper below; plain `docker compose` selects a different project.

## 7. Private readiness and backup

```bash
python3 scripts/install-aws-production.py verify
sh scripts/aws-production-compose.sh ps
curl --cacert certs/ca.crt https://127.0.0.1:8334/_froth/ready
curl --cacert certs/ca.crt https://127.0.0.1:8134/_froth/ready
curl --cacert certs/ca.crt https://127.0.0.1:8144/_froth/ready
python3 scripts/backup-aws-production.py --output-dir /opt/froth-backups
```

Expected: all four containers healthy, control plane initialized, two ready workers with matching revisions, no telemetry spool/drop errors. The backup includes DB, decryption keys, license, UI files, branding and internal TLS material; protect it like the state export and copy it off-host. It does not include Docker images or Caddy's public certificate storage. Retain the source release and private image export separately. This package does not schedule backups automatically; agree a retention/off-host backup policy before relying on production.

Keep `certs/ca.key` private and outside public directories. Internal leaf certificates last 397 days; this script verifies existing certificates and does not automatically rotate/renew them. Schedule a maintenance renewal before expiry, replace the relevant TLS volume contents, restart one worker at a time and recheck readiness. Public Caddy ACME certificates renew automatically when their validation conditions remain available. A Cloudflare Origin certificate is separately managed by your operator.

## 8. Publish the hostname with Caddy

First point the approved DNS name to the EC2 public/Elastic IP and confirm security-group rules. The command below replaces the entire host Caddyfile and backs up its managed files. Use it on the dedicated gateway VM; if Caddy already serves other sites, merge the generated gateway block into the existing configuration instead of using this replacement command.

### Option A: public certificate managed by Caddy

Recommended simplest direct-EC2 setup. Make the DNS record DNS-only while obtaining/testing the certificate. Caddy needs certificate validation connectivity, usually public TCP 80/443. Use a controlled test hostname first if you need public acceptance before assigning the final production hostname.

```bash
python3 scripts/publish-aws-production.py \
  --domain frothaigw.com \
  --replace-caddyfile
systemctl status caddy --no-pager
journalctl -u caddy -n 60 --no-pager
```

### Option B: Cloudflare proxy with your Origin certificate

Use a Cloudflare Origin certificate covering **the actual production hostname** and Cloudflare SSL mode **Full (strict)**. Your old `placsoft.in` certificate may not cover `frothaigw.com`; check its SANs. Origin certificates are intended for Cloudflare-to-origin traffic and are not trusted as public browser certificates on a direct DNS-only connection.

```bash
python3 scripts/publish-aws-production.py \
  --domain frothaigw.com \
  --origin-cert /etc/ssl/cloudflare/frothaigw_origin.pem \
  --origin-key /etc/ssl/cloudflare/frothaigw_origin.key \
  --replace-caddyfile
```

The tool checks the hostname, expiry and matching key before configuring Caddy. It trusts the new internal CA for Caddy-to-container traffic, never disables TLS verification, routes `/v1/*` to both workers and sends portal/admin paths to the control plane. `/internal/*` and `/_froth/*` are not publicly exposed. Admin APIs share the public hostname and still require their normal authentication/RBAC; use your network restrictions if admin access should be private.

Default client-address handling uses Caddy's actual connection peer. Behind Cloudflare this may be a Cloudflare address, not the end user. Do not enable IP-based end-user policies or claim accurate client-IP analytics until you configure trusted Cloudflare proxy ranges and forwarded-header handling deliberately. Do not broadly trust arbitrary forwarded headers.

Reference: [Caddy reverse-proxy behavior](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy).

## 9. Acceptance before switching applications

Visit `https://frothaigw.com`, sign in with your migrated admin account and complete MFA when enrolled. Do not create a second company or a fresh bootstrap user: the restored deployment is already initialized. If the existing superadmin cannot sign in, diagnose the restore rather than running setup again.

Use the included Postman collection with the **Froth AWS Production** environment. Set `base_url` to the approved hostname and enter credentials privately. Imported API keys are retained as hashes and cannot be displayed or recovered; use the application's existing key. Do not paste secrets into screenshots or shared logs.

Checklist:

- Check users/roles, connections, model configs, prompts, guardrails, API-key scopes and license in the portal.
- Render `pp-crm-search-f9bade` and compare returned message content to the approved Contabo result.
- Call chat using `x-portkey-config: pc-kb-que-2ad49a`; verify HTTP 200 and the intended ILMU model. Supply a known-valid application key authorized for the resources. Do not enable unsupported imported configurations to make a test pass.
- Run a synthetic input guardrail block/redaction test and inspect its request trace.
- Check input/output tokens, latency, policy decisions, trace IDs and administrative audit events. Unpriced models should show unpriced usage; do not invent a model price.
- Check a wrong/revoked key is rejected and normal/read-only users cannot perform admin changes.
- Test each worker independently through its private endpoint with `curl --cacert certs/ca.crt`, then test the public endpoint. A single successful public call does not prove both workers served traffic.
- Test worker failover during a controlled window: stop runtime-a using the production wrapper, wait at least one health-check interval, send a short public call, then start runtime-a and verify both workers/revisions again. Do not stop both workers. Never use an active customer conversation for failover testing.
- Confirm integration behavior using the developer's actual prompt-render + RAG-history + chat sequence. Portkey compatibility is the supported subset documented in the included developer manual, not blanket parity for every Portkey API.

Minimal public examples (set the key privately; do not save shell history containing it):

```bash
read -rs FROTH_API_KEY
export FROTH_API_KEY
curl --fail-with-body https://frothaigw.com/v1/prompts/pp-crm-search-f9bade/render \
  -H "x-portkey-api-key: $FROTH_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"variables":{}}'
curl --fail-with-body https://frothaigw.com/v1/chat/completions \
  -H "Authorization: Bearer $FROTH_API_KEY" \
  -H 'x-portkey-config: pc-kb-que-2ad49a' \
  -H 'Content-Type: application/json' \
  -d '{"model":"ILMU-text","messages":[{"role":"user","content":"Explain a VPN in one short sentence."}],"max_tokens":80,"temperature":0.2}'
unset FROTH_API_KEY
```

Do not add the same rendered prompt twice. The legacy config-selection flow intentionally leaves rendering to the application. The prompt-render request accepts `variables`; legacy top-level generation options do not override config generation settings here.

When accepted, switch one canary application base URL first. Keep its existing Portkey-compatible key/config/prompt IDs. Monitor errors, latency and tokens before moving the other applications. Application traffic and admin changes after the export do not synchronize between Contabo and AWS. Do not treat a stale preproduction restore as a production backup.

## 10. Operations, failure recovery and rollback

```bash
# All application operations use the same project/overlays.
sh scripts/aws-production-compose.sh ps
sh scripts/aws-production-compose.sh logs --tail=100 control-plane runtime-a runtime-b
python3 scripts/install-aws-production.py verify
python3 scripts/backup-aws-production.py --output-dir /opt/froth-backups
```

Never run `down -v`, `docker volume prune`, or a restore over production as troubleshooting. Do not share a complete `docker inspect`/environment output: it contains credentials. Container logs and request content may also be sensitive.

The installer checkpoints phases under `.production-install/state.json` and holds an exclusive install lock. Rerunning the same archive resumes recorded phases; a completed install only rechecks health. A different archive is refused. If `.env` was created but the process crashed before recording `environment`, stop and have the operator review the files rather than deleting them blindly. If PostgreSQL restored successfully but a crash happened before phase `restored` was recorded, rerun refuses the populated database. Verify the original archive/checksum, database content and that this is the new isolated production project; then an operator may set the checkpoint to `restored` and rerun the same command. Do not change checkpoints merely to suppress an unexplained failure. Failed `pg_restore` uses a single transaction; it does not partially commit application tables.

If private readiness fails, review the relevant component logs and license expiry, internal TLS, worker tokens and provider network connectivity. For unavailable ILMU credentials after restore, verify the preserved encryption key; do not rotate it as a fix. Caddy publication failures restore the previous managed Caddy files. Certificate issuance can still fail asynchronously after Caddy starts; inspect its journal and DNS/80/443 reachability.

Before any production traffic, rollback is straightforward: leave applications on Contabo, restore DNS if changed, and stop only the new production application containers. Keep its DB volumes/backup for diagnosis. Once AWS receives real writes or requests, take a production backup and plan rollback from the current production state; do not overwrite it with the earlier preproduction snapshot. Rolling back a gateway image is separate from rolling back schema/data. This release does not automate destructive downgrade/restore operations.

Protect backups off-host, test recovery on an isolated VM and define your RPO/RTO before launch. A private backup plus a private image export and release checksum is the minimum recovery set; infrastructure also owns public DNS, Caddy configuration/certificates, host access and AWS network recovery.

## 11. Included operator/developer material

- `docs/AWS-PRODUCTION-INSTALLATION.html`: readable version of this guide.
- `docs/integration/PORTKEY-COMPATIBILITY.html`: supported URL-only migration contract and limitations.
- `docs/integration/YTL-RAG-MIGRATION.html`: prompt render/RAG/chat developer flow.
- `docs/integration/API-CATALOG.html`: endpoint catalog.
- `docs/integration/postman/Froth-AI-Gateway.postman_collection.json` and `Froth-AWS-Production.postman_environment.json`: manual API tests; credentials blank.
- `docs/AWS-PRODUCTION-VERIFICATION.md`: local packaging/test evidence and remaining operator acceptance.

The package does not prove AWS connectivity or a successful production migration until these steps are run against the actual host and live Contabo export.
