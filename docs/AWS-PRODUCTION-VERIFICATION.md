# AWS production package — verification record

Date: 5 December 2026. Scope: local isolated validation, not an AWS deployment.

## Completed locally

- Ten migration-boundary tests: checksum verification, tamper/unlisted-file rejection, archive traversal/symlink rejection, old-Mac-bundle rejection, license signature/current validity/one-year term checks, Caddy routing and explicit Cloudflare origin mode.
- Docker Compose rendering: distinct production project, three HTTPS loopback bindings, no published PostgreSQL/HTTP port, licensing required, no temporary profile enabled.
- Actual disposable-container round trips for encryption material containing dollar signs, interpolation syntax, backslashes (including a trailing backslash), quotes and punctuation. Original key bytes retained.
- New internal CA and service certificates generated; reuse validated; Caddy's real configuration validator accepted the rendered proxy configuration with the trusted internal CA.
- Current source application Docker image built successfully from both the working tree and the extracted distribution archive, including the Go executable and portal build stage (cached portal build reused unchanged inputs).
- Go package tests passed in the Go 1.26 container. Database-dependent application tests requiring their own fixtures may skip in this generic run; the dedicated migration exercise below uses a real PostgreSQL database.
- Full installer exercised against synthetic PostgreSQL 16 state in a separate Docker project: promoted fixture images, signed test license, encrypted provider credential restored/decrypted, fresh production-internal TLS, four healthy components and matching worker revisions.
- Synthetic restore retained inference-key digest, imported config revision/source ID, enrolled MFA ciphertext and administrative audit event; removed old sessions/platform tokens, pending MFA, old worker registry/secret and preproduction request events.
- Live-state exporter and full private recovery-backup utility exercised on the synthetic running deployment; export hashes validated and original encryption material retained.
- Repeating the completed installation rechecked readiness and did not repeat the restore.

## Still required on your infrastructure

The actual Contabo export must be created on that host. Its running image IDs, current configuration, keys and active license are not inferred from the local Mac. No real provider traffic, DNS changes, Caddy publication, AWS installation or AWS IAM/security-group changes were performed for this package.

Validate actual EC2 architecture, disk/network access, provider connectivity, production certificate issuance, existing administrator/MFA login, Portkey-compatible prompt/render + config chat calls, user permissions, real usage/trace/audit records, each worker and load-balancer failover. Keep production applications on the existing endpoint until those checks pass.

## Reproducible local checks

```bash
python3 -m unittest discover -s tests/deployment -v
python3 -m py_compile scripts/install-aws-production.py scripts/export-contabo-production-state.py scripts/publish-aws-production.py scripts/backup-aws-production.py
bash -n scripts/aws-production-compose.sh scripts/install-ubuntu-prereqs.sh scripts/prepare-native-tls.sh deploy/aws-production/generate-internal-tls.sh
```

The optional `tests/deployment/migration_smoke.py` is for development only. It requires a QA gateway image named `frothai-aws-production-qa:20261205`, database image `frothai-ai-postgres:local`, free loopback ports 8334/8134/8144 and explicit `FROTH_AWS_MIGRATION_QA=1`. It creates and removes only its named disposable QA projects/resources. Do not run it on your production VM.

The operator installer intentionally rejects a populated target database. Its resume/checkpoint instructions require review after an interrupted restore; the package does not silently discard an existing database.
