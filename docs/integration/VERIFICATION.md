# Integration pack verification

Reviewed 4 December 2026 against the implemented Froth gateway, not a proposed API.

## Checked

- Inference paths, alias/key semantics, text-only message validation, prompt rendering/prepending, defaults/overrides, guards, retry/fallback eligibility, buffering, usage/receipt fields and error behavior were checked in `runtime-go/main.go`, `ai_config.go`, `migration.go`, `planes.go` and related authorization code.
- The management contract is copied from `runtime-go/openapi.json`: OpenAPI 3.1.0, contract version 0.11.0, 57 catalog operations. The separate inference contract documents the implemented three inference paths; it does not add runtime routes.
- Python examples passed syntax checks. JavaScript examples passed `node --check`; the shell example passed `sh -n`.
- The standard-library Python client, Node fetch client and cURL shell wrapper were executed against a localhost mock: successful text response and blocked 403 response, correct endpoint/auth/body/variables, quote/newline/Unicode encoding, one request per run, trace extraction and no key in output.
- Python/Node SDK snippets were executed against local SDK stubs to verify argument/receipt wiring. Their `base_url`/`baseURL`, retries, extra-body and response-access patterns were checked against official SDK documentation. This is not a live SDK-version/provider acceptance test.
- Bruno JSON bodies and key-variable references were checked programmatically; no real key is supplied. The collection has not been executed inside the Bruno UI as part of this guide preparation.
- Both OpenAPI JSON files parse, and their local `$ref` references resolve. This is not an exhaustive third-party OpenAPI conformance certification.
- HTML table of contents/local links, pack checksums and the documentation-only ZIP are checked during generation/final review.

No paid model calls, customer requests, gateway configuration changes, AWS deployment or Portkey cutover were performed to produce this guide. No deployment archive, customer database, actual provider/application key, private certificate or recovered prompt body is included.

## YTL must still accept per application

Confirm the active environment URL, issued application key, enabled alias, required prompt variables/version, policies, provider model, embedding/index compatibility and retry/streaming expectations. Execute the guide's migration checklist in an approved environment. Imported configuration names do not establish parity. Production cutover requires application/gateway-owner approval and a rollback plan.

A localhost mock verifies client wiring, not the quality of model output, network access, latency, spend, provider capability or production availability. SDK dependency versions must be locked and tested by the consuming application. Historical gateway test reports remain separate evidence and were not rerun for this documentation-only change.

Reproducible example checks from the source repository:

```bash
python3 scripts/verify-integration-examples.py
python3 scripts/build-integration-guide.py
```

## YTL RAG client verification — 4 December 2026

Seven offline unittest cases passed for the supplied RAG migration: context/history ordering and cutoff, paired history, Pydantic v1/v2 entries, invalid input, duplicate instructions, exact config/prompt mapping, request/auth/timeout contract, safe logs and error handling without client retries. HTTP responses were mocked. Run `python -m unittest discover -s docs/integration/examples/tests -v` from the repository root with `requests` installed (or use the packaged `examples/tests` location).

No live ILMU call or gateway configuration was performed for this addition. The source prompt content, exact guard definitions, deployment host, issued key and approved alias mappings still need environment acceptance. Retry semantics are documented as differing from Portkey.

## Portkey compatibility update — 4 December 2026

`go test -race ./...` and `go vet ./...` passed with the compatibility update. Six new Go tests cover inference header authentication/management isolation, config ID mapping/scope/conflicts, render envelope/scope/version validation, ambiguous mapping/routing, administrator-only key import validation, and render-then-chat over the HTTP handler with a mock upstream. The HTTP test also verifies a caller cannot forge the internal marker to suppress native prompt rendering. All earlier client/OpenAPI checks passed. Generated manual HTML relative links and all update archive checksums passed. No live Contabo update, database key-import operation or paid provider call was performed.
