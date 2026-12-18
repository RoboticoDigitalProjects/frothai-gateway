# Froth AI Gateway — compatibility test kit

Run on MacBook or Contabo with Python 3. Standard library only; no pip dependencies. HTTPS verification is always enabled. No saved keys, raw responses or prompt bodies are bundled. Keep your terminal private and enter requested secrets using the hidden prompts. Do not send keys in chat or commit populated environment files.

## 1. Public checks — no credentials or model calls

```sh
python3 test_gateway.py
```

Checks portal HTTPS, deployment initialization, authentication requirements for models/management and invalid-key rejection on prompt rendering. An expired license or proxy denial causes failure rather than being counted as a pass. Read the report status to distinguish infrastructure and authentication failures.

## 2. Read-only authenticated checks

```sh
python3 test_gateway.py --auth --admin
```

Prompts separately for an inference key and personal Platform API token. Checks both legacy/Bearer inference auth; confirms the inference key cannot manage resources; reads identity, providers, configs, prompts, guards, keys, workers, events, analytics and migrations. Checks that the new key-import operation is documented. A 200 collection response proves API access, not that every imported resource is executable. A scoped user token may receive expected role/grant denials; run this broad administrator acceptance suite as Admin/Super Admin.

Create a personal Platform API token through the approved signed-in UI/account workflow if required. An inference key is not a Platform API token. Never reuse a provider key as either credential.

## 3. Optional existing-key import — credential creation

All inference keys were revoked in the inspected live portal. Import an approved existing application key before application authentication testing. This operation creates an independent Froth credential; it does not revoke or synchronize the Portkey credential.

```sh
python3 test_gateway.py --admin --import-key \
  --service-id YOUR_FROTH_PROVIDER_CONNECTION_ID
```

This explicitly imports the supplied key for 365 days scoped to that connection and waits five seconds for normal worker sync. Existing keys return 409; the tool treats this as a failed import rather than assuming ownership/scope/expiry are correct. For an already registered key, omit `--import-key` and use `--auth`. Revoke with the normal management workflow when appropriate. Never import a made-up key or provider key in place of the application key.

## 4. Prompt render — no LLM call

Create `variables.json` containing a JSON object with the actual template's required variables. Example shape only:

```json
{"team":"YTL"}
```

```sh
python3 test_gateway.py --auth \
  --prompt-id YOUR_EXISTING_PORTKEY_PROMPT_ID \
  --variables-file variables.json
```

Validates `data.messages`, message roles/text and authentication. It does not prove exact content parity: compare the result privately against the original published Portkey template and version. The script omits rendered text from its report.

## 5. Render then chat — exactly one real model call

```sh
python3 test_gateway.py --auth --admin --chat \
  --config-id YOUR_ENABLED_PORTKEY_CONFIG_ID \
  --prompt-id YOUR_EXISTING_PORTKEY_PROMPT_ID \
  --variables-file variables.json
```

Uses synthetic context/question, prepends rendered messages client-side, sends the unchanged config header, validates choices/usage/trace, and polls the request log for its trace. If requested prompt rendering fails, no chat is sent. The request asks for at most 80 output tokens; a config's generation override can supersede this, so inspect its settings first. There is no client inference retry. Management reads poll telemetry only; they never repeat the LLM call.

Without `--prompt-id`, chat tests the original application's no-template path. With `--admin`, the script checks the log after chat using a bounded asynchronous telemetry poll. Token usage must be provider-reported; neither answer quality nor exact prompt/guard parity is inferred from HTTP 200.

For an initial working connection test, the inspected installation has enabled config `ilmu-v3-1-test`. `--config-id ilmu-v3-1-test --chat --auth` exercises the config-header path, but does NOT prove an imported production config is ready. Do not select the disabled `pc-crm-co-951e30` and expect a successful call: its moderation integration must be resolved first. No script enables configs or clears blockers.

## 6. Local Contabo worker health

```sh
bash check_contabo.sh
```

Run only on Contabo. Uses `/opt/froth-deploy/frothai-gateway`, existing Compose wrapper and internal CA. Checks all three readiness endpoints, matching worker revisions and reported telemetry errors/drops. Does not restart services or prove failover under load.

## 7. Offline test-kit self-test

```sh
python3 -m unittest -v test_test_gateway.py
```

The source-update package also contains the Go regression suite in `runtime-go`. Developers with the matching Go toolchain can run `go test -race ./...` and `go vet ./...` there. Those tests use mock upstreams and test fixtures; do not confuse them with live provider acceptance.

## Reports and limitations

Default report: `froth-test-report.json`, mode 600. Override with `--report /path/report.json`. Exit codes: 0 all requested checks passed; 1 one or more checks failed; 2 invalid input or incomplete execution. Reports contain test names, HTTP statuses, elapsed times and approved token/trace fields; no credentials, rendered prompts or model answer text. Environment variables `FROTH_TEST_API_KEY` and `FROTH_TEST_PLATFORM_TOKEN` are optional for approved automation; interactive hidden prompts are preferable for manual testing.

Read `LIVE-VALIDATION-20261204.md` for checks actually performed. This kit does not run destructive RBAC/key revocation tests, worker shutdown/failover, rate-limit load, jailbreak/PII parity, embeddings or every CRUD operation automatically. Those need their own test fixture, approved cases and provider configs. A healthy service is not full Portkey parity.
