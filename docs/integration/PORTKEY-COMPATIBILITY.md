# Froth AI Gateway — Portkey application compatibility

Developer and Contabo update manual · 4 December 2026

## 1. What changes in your application

Target public base: `https://frothaigw.placsoft.in/v1`.

After installing and accepting this update, registering the existing application keys, and validating imported config/prompt IDs, the supplied YTL integration can keep its headers and request bodies. Change every Portkey inference/render base URL to the Froth base above. This includes the URL inside `render_portkey_prompt`, if it is separate or hardcoded. No change to application message construction is required for the demonstrated text RAG flow.

This is a tested compatibility subset for that flow, not a claim that every Portkey API or SDK method is implemented. The live Contabo service has NOT been updated by preparing this package. Do not change production application URLs before the acceptance checks below pass.

## 2. Inference and render endpoint catalog

| Method | Public URL | Authentication | Purpose |
| --- | --- | --- | --- |
| GET | `https://frothaigw.placsoft.in/v1/models` | Existing imported key in `x-portkey-api-key`, or Froth Bearer inference key | Enabled permitted config aliases |
| POST | `https://frothaigw.placsoft.in/v1/prompts/{prompt_id}/render` | Same inference authentication | Render text messages, no LLM invocation |
| POST | `https://frothaigw.placsoft.in/v1/chat/completions` | Same inference authentication | Text chat with usage and Froth receipt |
| POST | `https://frothaigw.placsoft.in/v1/embeddings` | Same inference authentication | Compatible embedding provider through a selected config |

`{prompt_id}` may be an imported Portkey prompt source ID or its Froth record ID. Chat/embedding config headers may contain the imported Portkey config source ID, Froth config ID or alias. Resolution stays within the authenticated company's data and fails if missing or ambiguous. Imported resources remain subject to their enabled state, credentials, migration blockers and inference-key scope.

## 3. Prompt Render API

```bash
curl --request POST \
  'https://frothaigw.placsoft.in/v1/prompts/YOUR_EXISTING_PROMPT_ID/render' \
  --header 'x-portkey-api-key: YOUR_EXISTING_APPLICATION_KEY' \
  --header 'Content-Type: application/json' \
  --data '{"variables":{"team":"YTL"}}'
```

Illustrative response for a template `You assist {{team}}.`:

```json
{
  "data": {
    "messages": [
      {"role":"system","content":"You assist YTL."}
    ]
  }
}
```

Read `response.json()["data"]["messages"]` and add context/history/question exactly as in your existing helper. This endpoint returns rendered messages only; it does not reproduce every Portkey prompt-detail field or source generation parameter. Confirm your existing helper reads messages from this envelope. If it expects other fields, capture its exact contract before cutover.

Variables merge over template defaults. Unresolved variables return 400. Optional body `version` must be a positive numeric Froth prompt version; omitted means the current imported version. Portkey version UUIDs/labels and version selectors embedded in IDs are not implemented. Compare the current imported prompt with the source's published prompt before switching; latest imported and published source versions must not be assumed equal.

Render does not invoke the model or consume model tokens. A service-scoped key can render only a prompt owned by that connection or referenced by one of its enabled configs. Company-wide inference keys can render company prompts.

## 4. Chat Completions API — retain your config ID

```bash
curl --request POST \
  'https://frothaigw.placsoft.in/v1/chat/completions' \
  --header 'x-portkey-api-key: YOUR_EXISTING_APPLICATION_KEY' \
  --header 'x-portkey-config-id: YOUR_EXISTING_PORTKEY_CONFIG_ID' \
  --header 'Content-Type: application/json' \
  --data '{
    "model":"ilmu-v3.1",
    "temperature":0.2,
    "stream":false,
    "messages":[
      {"role":"system","content":"YOUR_ALREADY_RENDERED_PROMPT"},
      {"role":"system","content":"KB Relevant context:\nVPN password reset is available in the employee portal."},
      {"role":"user","content":"How do I reset my VPN password?"}
    ]
  }'
```

The config header selects the imported Froth config; its connection selects the actual upstream model, host and secret. The original body `model` can remain unchanged. The config's generation overrides still take precedence. Do not send the ILMU/provider key in your application call.

Also accepted: `x-portkey-config: YOUR_CONFIG_ID`. Conflicting config headers fail with 400. Inline JSON configs and per-call arbitrary provider/custom-host/credential overrides are not supported. A legacy `x-portkey-api-key` authenticates inference only, never management. When it is present, it takes precedence over Authorization for inference; an invalid legacy key never falls back to another credential.

**Prompt behavior:** a request with either legacy config header uses caller-supplied messages, as your original application does. Froth does not prepend the config's attached prompt on that path. A native request without those headers uses the existing Froth behavior: select a config using `model` (ID or alias), render its pinned attached prompt with `variables`, then prepend it. Choose one flow deliberately. The compatibility marker is internal, stripped before the provider call and cannot be trusted from a public request body.

Successful chat responses preserve the OpenAI-compatible `choices` and `usage` structure, with Froth evidence in `frothai`. Typical fields:

```json
{
  "choices":[{"message":{"role":"assistant","content":"Use the employee portal to reset your VPN password."}}],
  "usage":{"prompt_tokens":100,"completion_tokens":20},
  "frothai":{"trace_id":"TRACE_ID","request_id":"REQUEST_ID","node":"runtime-a"}
}
```

This is illustrative: IDs, counts, timing, choices and provider-specific fields vary. Capture the returned trace ID and use Request logs to inspect worker spans, guard decisions and usage. Costs require configured pricing; unpriced requests are not free requests.

## 5. Preserve existing application keys

An Admin or Super Admin registers each existing application key once through:

```http
POST /api/keys/import
Authorization: Bearer YOUR_PLATFORM_TOKEN
Content-Type: application/json
```

```json
{
  "name":"YTL RAG production application",
  "api_key":"ENTER_THE_EXISTING_PORTKEY_APPLICATION_KEY_PRIVATELY",
  "service_id":"YOUR_ILMU_CONNECTION_ID",
  "expires_days":365
}
```

Use a private request body file or a client secret variable, not a shared collection, chat, shell argument or committed example. Keep any private file mode 600 and remove it after import. Do not enable request-body logging around this endpoint. The server stores only the SHA-256 key digest. The response contains the ID, name, expiry and scope, never the submitted key. Normal Users cannot import keys.

Omitting `service_id` issues a company-wide inference key; use the intended connection scope where possible. Expiry is 1–365 days and defaults to 365. This import creates an independent Froth credential: Portkey expiry, revocation and usage do not synchronize automatically. Revoking in Portkey does not revoke Froth. Revoke in Froth using `DELETE /api/keys/{id}` and allow worker sync to propagate. Existing and revoked digests cannot be reimported through this endpoint. Ordinary `GET /api/keys` displays usage/revocation information; its legacy prefix display is cosmetic and does not expose the key.

Workers receive only token digests and configuration through the existing encrypted snapshot mechanism; they keep proxying requests directly. There is no Portkey dependency at request time. No additional proxy/container is required.

## 6. All management integration endpoints

See the complete [Platform API catalog](API-CATALOG.html), [main developer manual](GUIDE.html), and `platform-openapi.json`. The catalog groups every documented method with request schema/examples, parameters and statuses. In the live portal, use the authenticated Admin API explorer; machine-readable contract: `GET /api/openapi.json`.

Management origin is `https://frothaigw.placsoft.in`, without `/v1`. Use a portal session or personal Platform API token, not an inference key. Tokens inherit the owner's current role/grants. Token issuance and MFA operations require a signed-in session. MFA enrollment/login and role restrictions remain enforced; compatibility headers do not bypass them.

## 7. Compatibility limits and acceptance

Covered by this update: inference header authentication with registered keys; imported source ID resolution; text prompt render envelope; chat/embedding config selection; caller-rendered prompt ordering; existing usage/traces and scope enforcement.

Not claimed as Portkey parity: prompt completions endpoint, Responses API, native messages API, tools, multimodal payloads, live token streaming, arbitrary metadata/forward headers, feedback APIs, inline configs, dynamic provider credentials, semantic guardrail equivalence, version labels/UUIDs, or all SDK control-plane calls. Streaming remains Froth's validated buffered SSE mode. Retry eligibility/backoff still differs from Portkey. Exact prompt rendering syntax and guard behavior must be tested on your actual templates.

Before replacing the production URL:

1. Confirm the correct imported source IDs appear in `GET /api/migrations`, configs and prompts; no unresolved blockers.
2. Validate ILMU connection credentials, model, 0.2 temperature override, input/output guards and retry policy.
3. Compare rendered prompt messages against the source, including version, roles, variable defaults and order.
4. Import one approved existing application key and wait for both workers to synchronize.
5. Run the actual unmodified application function with only its render/chat base URLs changed. Confirm no duplicate prompt, same RAG context/history and correct duplicate-ticket input.
6. Exercise invalid keys, wrong service scope, missing variables, guard blocks, provider error/timeout and both workers. Compare complete prompts and generation parameters before latency comparisons.
7. Confirm usage/trace data and key revocation. Get developer sign-off before moving remaining applications.

The exact `render_portkey_prompt` implementation was not supplied. Its response parsing and any hardcoded Portkey URLs are therefore an explicit final acceptance item. A universal URL-only guarantee cannot be made for unknown application/API behavior.

## 8. Verification evidence

The local Go suite and race checks passed after adding this compatibility layer. Tests exercise legacy inference authentication, management isolation, config source-ID mapping and scope, ambiguous/missing IDs, prompt rendering/variables/envelope, key-import validation, and render-then-chat over the real HTTP handler with a mock upstream. The latter verifies no provider call during render, exactly one during chat, correct upstream model, no duplicated prompt, and usage/trace output.

No paid model calls or changes to live Contabo were performed. Database insertion for key import requires a deployment acceptance test; its authorization/input validation is covered locally. See the Contabo update instructions shipped with the package for backup and rollback.

Reference contract: [Portkey's official prompt-render integration example](https://github.com/Portkey-AI/portkey-cookbook/blob/main/ai-gateway/how-to-use-openai-sdk-with-portkey-prompt-templates.md). Froth's supported subset is described above rather than implying every Portkey response field is reproduced.
