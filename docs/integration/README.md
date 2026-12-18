# Froth AI Gateway — YTL developer integration guide

**Audience:** YTL application developers moving existing Portkey integrations to Froth AI Gateway.  
**Edition:** 4 December 2026 · Current implemented API.  
**Scope:** Product use, inference integration, prompt/config migration, troubleshooting and acceptance. This is not an AWS installation or gateway-maintainer manual.

For the new URL-only compatibility update, start with [Portkey application compatibility](PORTKEY-COMPATIBILITY.html) and the [complete Platform API catalog](API-CATALOG.html). These additions require deployment of the compatibility update; earlier alias-based client examples remain available.

Start with sections 1–4 for a first request. Use sections 5–9 to migrate application behavior. The `examples/` directory contains Python, JavaScript, cURL and Bruno requests. `inference-openapi.json` describes chat, embeddings, model discovery and the compatibility prompt-render endpoint; `platform-openapi.json` is the separate management contract. `GUIDE.html` is an offline reading/printing version of this document.

For the supplied YTL RAG function, start with the [YTL RAG migration recipe](YTL-RAG-MIGRATION.html), its [source document](YTL-RAG-MIGRATION.md), and `examples/ytl_rag_client.py`. It covers context, history, optional prompt selection and duplicate-ticket handling.

## 1. What developers need from the gateway administrator

| Item | Example / explanation |
|---|---|
| Portal URL | `https://YOUR_FROTH_HOST` — browser UI, without `/v1` |
| Inference base URL | `https://YOUR_FROTH_HOST/v1` — use exactly one `/v1` |
| Froth AI inference key | Application credential issued in **API keys**; not a Portkey key or upstream provider key |
| Published model/config alias | An enabled alias approved for your application, returned by `/v1/models` |
| Prompt contract | Pinned version, required variables, defaults and whether the template already includes user messages |
| Policy contract | Attached input/output rules, rate limit, cache behavior, timeout, retries and fallback |
| Access / environment | Which connection your key can invoke, approved test versus production endpoint, support contact |

The host is a placeholder throughout this guide. Do not assume an example domain is the active YTL production endpoint. Ask the administrator to confirm the public URL and alias. Do not use private worker ports directly in normal application configuration.

Keep inference keys in your backend's secret store. Do not put them in a browser SPA, mobile application binary, frontend environment exposed to users, source repository or shared Bruno export. Your backend should call Froth on behalf of its users. The standard integration does not require application developers to know provider credentials, worker IDs or deployment details.

### Three distinct credentials

| Credential | Used for | Do not confuse with |
|---|---|---|
| Froth AI inference key | Application calls to `/v1/*` | Provider/OpenAI/ILMU keys or Portkey keys |
| Portal account / MFA | Human sign-in, Playground and permitted UI configuration | Your backend's long-lived application identity |
| Platform automation token | Authorized calls to `/api/*` for resource management/reporting | An inference key; it cannot invoke `/v1` |

An administrator stores the upstream model credential in a Froth connection. Your application supplies only its Froth inference key. A key can be restricted to a primary connection. The configured fallback/weighted targets of an allowed config remain part of that config's delegated execution; ask the administrator which upstreams the alias may use.

## 2. Product concepts: Portkey to Froth

```text
Application → published model alias → pinned prompt + input guardrails
            → configured model connection / fallback → output guardrails
            → answer + usage + execution receipt
```

| Concept in an existing Portkey integration | Froth equivalent / migration action |
|---|---|
| Portkey inference endpoint | Confirmed Froth base URL ending in `/v1` |
| Portkey API key | A newly issued Froth inference key, sent as Bearer authorization |
| Virtual key / provider selection | Administrator-managed model connection; application normally selects its published alias |
| Config ID / `x-portkey-config` | Native: config ID/alias in JSON `model`. Compatibility update: retain the imported source ID in a supported config header |
| Prompt template / prompt version | Froth prompt attached to the alias/config, with an explicit pinned version |
| Prompt-completion API call | Chat-completion request using the alias plus a `variables` object and non-empty `messages` |
| Guardrails | Ordered rules attached to the config; review actual implemented checks and block/redact behavior |
| Logs / trace | **Request logs**, plus the returned `frothai.trace_id` / `X-Froth-Trace-ID` |
| Usage / costs | **Usage & spend**, provider-reported usage and configured price estimates |
| Workspace / permissions | Single-company portal with explicit connection grants; no application workspace-routing header required |

**The new compatibility update targets the supplied YTL text RAG flow.** Existing key/config headers and prompt rendering are supported after update and registration. Other Portkey-specific SDK calls, metadata, feedback, logging or retry assumptions still require review. Froth exposes a supported subset of OpenAI-style chat and embeddings plus its own management API. Importing a Portkey inventory does not prove identical production behavior.

### Where to work in the portal

| Screen | Developer use |
|---|---|
| Models / Connections | Review the permitted configured models and upstream connection; write access depends on grants |
| Model configs | Find the public alias, prompt pin, rules and execution controls |
| Pipelines | Inspect the execution sequence of that same config, not another route to configure |
| Prompts | Inspect/edit permitted templates and published history |
| Guardrails | Inspect/edit permitted deterministic rules; they only execute when attached/enabled |
| Playground | Test an enabled config and variables using your portal session |
| API keys | Issue/revoke an allowed application key and inspect its recent usage; save the raw key when shown once |
| Request logs | Search requests, inspect policy decisions, usage, errors and stage timing |
| Usage & spend | Review filtered aggregate request/token/cost information |
| Audit trail | Review permitted management history; not a retained prompt/response transcript |
| Account security | Enroll an authenticator and save recovery codes for UI login |
| Admin API | Authorized management API explorer; administrator access is required to the explorer UI |

Unassigned connections/resources are hidden. Read-only access does not permit Playground execution or inference-key creation. Ask an administrator for the minimum connection access needed. MFA protects UI login; you do not send a TOTP code with every application inference request.

## 3. First request in five minutes

Set non-secret configuration on your development backend:

```bash
export FROTH_BASE_URL='https://YOUR_FROTH_HOST/v1'
export FROTH_MODEL_ALIAS='YOUR_PUBLISHED_ALIAS'
```

Populate `FROTH_API_KEY` through your approved secret mechanism. The examples expect it in the process environment; never commit a populated environment file. Host, alias and key must belong to the same approved environment.

### Discover permitted aliases

```bash
curl --fail-with-body --silent --show-error \
  "$FROTH_BASE_URL/models" \
  -H "Authorization: Bearer $FROTH_API_KEY"
```

Representative shape:

```json
{"object":"list","data":[{"id":"YOUR_PUBLISHED_ALIAS","object":"model","owned_by":"FrothAI Gateway"}]}
```

Discovery lists enabled aliases your key can use. It is not the upstream provider's full catalog or a capability guarantee. An empty list can mean no enabled/scoped aliases are available. A provider model name such as `ilmu-v3.1` or `qwen3-vl-8b` is not automatically the public alias.

### Call chat completions

```bash
curl --silent --show-error --max-time 75 \
  "$FROTH_BASE_URL/chat/completions" \
  -H "Authorization: Bearer $FROTH_API_KEY" \
  -H 'Content-Type: application/json' \
  -d "{\"model\":\"$FROTH_MODEL_ALIAS\",\"messages\":[{\"role\":\"user\",\"content\":\"Explain a VPN in two short sentences.\"}],\"max_tokens\":150,\"temperature\":0.3,\"stream\":false}"
```

For reusable scripts use `examples/chat.py` or `examples/chat.sh` rather than interpolating arbitrary user text into shell JSON. The samples use text-only requests. Keep the first verification input synthetic and non-sensitive.

Read the answer from `choices[0].message.content`. A representative non-streaming response can include:

```json
{
  "choices": [{"index":0,"message":{"role":"assistant","content":"Example answer."},"finish_reason":"stop"}],
  "usage": {"prompt_tokens":25,"completion_tokens":30},
  "frothai": {
    "request_id":"EXAMPLE_REQUEST_ID",
    "trace_id":"EXAMPLE_TRACE_ID",
    "pipeline":"YOUR_PUBLISHED_ALIAS",
    "revision":1,
    "cache":"miss",
    "stream_mode":"validated-buffered",
    "estimated_cost_usd":null,
    "cost_status":"not_configured",
    "cost_partial":false
  }
}
```

Values are illustrative, not an actual execution or a promise that every upstream returns identical fields. In particular a normalized `total_tokens` field is not guaranteed: calculate input plus output when both are reported. Usage may be unavailable; do not treat absent usage as zero.

## 4. Python, Node.js, HTTP and Bruno

### Python OpenAI-compatible client

Install the OpenAI Python library in your application's virtual environment and lock a version you have tested. Use **Chat Completions**, not the SDK's Responses API:

```python
import os
from openai import OpenAI

client = OpenAI(
    api_key=os.environ["FROTH_API_KEY"],
    base_url=os.environ["FROTH_BASE_URL"],
    timeout=75.0,
    max_retries=0,
)

answer = client.chat.completions.create(
    model=os.environ["FROTH_MODEL_ALIAS"],
    messages=[{"role": "user", "content": "Explain a VPN in two sentences."}],
    max_tokens=150,
    temperature=0.3,
    stream=False,
    extra_body={"variables": {"audience": "new office staff"}},
)
print(answer.choices[0].message.content)
receipt = (answer.model_extra or {}).get("frothai", {})
print("Trace:", receipt.get("trace_id"))
```

Omit or adapt the `variables` example unless the approved prompt expects `audience`. Standard SDK types may not expose every custom gateway property directly; raw HTTP JSON always contains the returned receipt. The SDK supports `extra_body` and `model_extra`, but its complete OpenAI feature set is not a Froth compatibility guarantee. We disable SDK retries to avoid layering automatic retries over gateway attempts. [Python SDK reference](https://github.com/openai/openai-python)

### Node.js OpenAI-compatible client

Use this from a server-side Node.js application with an approved/locked `openai` dependency:

```javascript
import OpenAI from "openai";

const client = new OpenAI({
  apiKey: process.env.FROTH_API_KEY,
  baseURL: process.env.FROTH_BASE_URL,
  timeout: 75000,
  maxRetries: 0,
});

const { data, response } = await client.chat.completions.create({
  model: process.env.FROTH_MODEL_ALIAS,
  messages: [{ role: "user", content: "Explain a VPN in two sentences." }],
  max_tokens: 150,
  temperature: 0.3,
  stream: false,
}).withResponse();

console.log(data.choices[0].message.content);
console.log("Trace:", response.headers.get("X-Froth-Trace-ID"));
```

For custom `variables` and complete receipt handling, the dependency-free `examples/chat.mjs` uses server-side `fetch` with the exact JSON body. The standard SDK's `_request_id` uses OpenAI's header conventions; use Froth's returned trace/body/header for Froth support. Do not enable browser SDK mode to ship a gateway secret to frontend users. [Node SDK reference](https://github.com/openai/openai-node)

### Bruno / Postman

Create a private environment with `FROTH_BASE_URL`, `FROTH_MODEL_ALIAS`, `FROTH_EMBEDDING_ALIAS` and the secret `FROTH_API_KEY`. Use a base URL ending in `/v1`.

1. GET `{{FROTH_BASE_URL}}/models`, Bearer `{{FROTH_API_KEY}}`.
2. POST `{{FROTH_BASE_URL}}/chat/completions`, same Bearer auth and `Content-Type: application/json`.
3. Body:

```json
{
  "model":"{{FROTH_MODEL_ALIAS}}",
  "messages":[{"role":"user","content":"Explain what a VPN is in two sentences."}],
  "max_tokens":150,
  "temperature":0.3,
  "stream":false
}
```

Open the `examples/bruno/` collection for prepared requests. Add the real key privately in Bruno; the supplied environment intentionally contains no key. Postman can import `inference-openapi.json`, then configure base URL and auth. The management contract is a **different** file and credential category.

## 5. Migrate an existing Portkey application

### Before changing code

Record the current application contract: Portkey config/prompt/version, provider model, prompt-variable names, system/user-message assembly, input/output policies, fallback/retry behavior, streaming expectations, token/timeout limits, logging metadata and every non-chat feature. Have the gateway administrator approve a mapping to an enabled Froth alias. Use `MIGRATION-MAPPING.csv` to track sign-off; it deliberately contains no real credentials.

With the compatibility update, `x-portkey-api-key` authenticates registered inference keys and `x-portkey-config-id` / ID-valued `x-portkey-config` selects an imported config. The examples below describe the optional native-client migration; retaining supported headers avoids those client changes. Virtual-key, metadata and arbitrary provider override behavior are not implemented. [Portkey header reference](https://portkey.ai/docs/api-reference/inference-api/headers)

### Typical code change

For a backend already using an OpenAI-compatible Chat Completions client:

| Change | Froth value |
|---|---|
| Base URL | Confirmed Froth inference base ending in `/v1` |
| Authentication | Froth inference key as `Authorization: Bearer ...` |
| `model` | Approved published config alias |
| Prompt invocation | Alias with attached pinned prompt; top-level `variables` extension if required |
| Portkey-specific headers | Native client: replace with Bearer + config selector. Compatibility client: retain supported key/config headers; see compatibility manual |
| SDK default retries | Set to zero initially and agree retry ownership with the gateway team |
| Streaming | Start with `stream:false`; test buffered SSE explicitly if needed |
| Correlation | Read `frothai.trace_id` / `X-Froth-Trace-ID`; adapt any Portkey-log lookup code |

A Portkey-specific SDK is not the preferred Froth client; use plain HTTP or the supported OpenAI-compatible chat interface. Native Anthropic/Gemini SDK calls are not direct substitutes for these endpoints: the application-facing Froth contract is not `/v1/messages` or a native Gemini generation API. The gateway adapter can call those providers behind a published text-chat alias.

Do not change the alias to the raw provider model just to fix a 404. Verify the enabled alias, environment, connection access and configuration propagation with the gateway administrator.

### Imported resources require acceptance

Imported connections/configs may remain disabled or blocked until credentials and unsupported behaviors are reviewed. Source model catalogs are metadata, not automatically runnable connections. Missing source versions or provider secrets are not recreated by the importer. Do not route production applications just because similarly named entries appear in the portal.

The learning config `qwen-learning` documents a historical example over upstream `qwen3-vl-8b`; it is a demonstration, not a guarantee that your environment exposes that alias. Likewise an ILMU connection name is not proof of an approved application alias. Obtain the actual mapping and prompt contract per application.

## 6. Prompts, configurations and guardrails

### Responsibility split

Application developers provide the published alias, user conversation, approved variables and optional request generation settings. The permitted config owner controls model connection, prompt/version pin, guard attachment, defaults/overrides, retries, timeout, quota and cache. A runtime request does not automatically create or publish a config.

**Configs and Pipelines are two views of the same executable configuration.** Do not create a separate API route or pipeline object just to call an alias. A change to a config increments its revision and becomes visible to connected workers after normal synchronization; allow a short propagation interval before acceptance tests.

### Prompt-variable example

Suppose an approved attached system template is:

```text
You are a helpful assistant for {{team}}. Explain concepts for {{audience}}.
Keep the answer within {{sentence_count}} sentences.
```

The call supplies:

```json
{
  "model":"YOUR_PUBLISHED_ALIAS",
  "messages":[{"role":"user","content":"Explain a VPN."}],
  "variables":{"team":"YTL Support","audience":"new office staff","sentence_count":2},
  "stream":false
}
```

Defaults stored with the prompt are combined with request variables. Request variables replace matching defaults; unresolved `{{variable}}` placeholders cause a 400 before inference. This is placeholder substitution, not a full Jinja/Handlebars execution engine.

The rendered template messages are **prepended** to the caller's messages. Chat still requires a non-empty text `messages` array. If your imported Portkey template already contains the user's question, do not blindly duplicate it in the application. Review the prompt/message assembly with the config owner and approve the complete request shape. A common simple contract keeps the user question in caller messages and system/context instructions in the attached template.

Saving a prompt creates a new version. Existing configs retain their pinned version until explicitly updated. The application normally continues using the same alias while the config owner publishes an approved version change. Passing a Portkey prompt ID/version header does not select a Froth prompt.

### Generation settings

Effective precedence is **config defaults → request fields → enforced config overrides**. A requested `max_tokens` or `temperature` can be overridden by the config. Ask the config owner when output length differs from your request; do not assume the backend ignored the parameter. Gateway-supported config keys do not guarantee identical behavior across providers.

### Guardrail outcomes

Rules must be attached and enabled for the selected config. They run in configured order within input/output stages:

- **Block:** stop with 403. An input block occurs before a provider call; an output block occurs after a provider may already have generated billable tokens.
- **Redact:** replace matching content and continue; the upstream can receive redacted input and your application can receive redacted output.
- **Observe:** record a match/decision without blocking or changing text.

Current checks are literal phrase, baseline injection phrases, email pattern, `SECRET_` marker, maximum length, RE2 regex and valid JSON output. JSON checks validate syntax, not a JSON Schema. These are deterministic baseline checks, not comprehensive semantic moderation, PII detection or a safety guarantee. Unsupported imported safety integrations require real review/integration; do not silently downgrade them.

Use the Playground with synthetic messages to test normal, redaction and blocking cases. The demonstration marker `FROTH_BLOCK_TEST` blocks only if an attached rule is actually configured for it; it is not a universal gateway command. Prompt/response bodies are not retained in request traces, so the application should preserve approved test inputs/results privately for acceptance evidence.

## 7. Embeddings, streaming, limits and reliability

### Embeddings

```bash
curl --silent --show-error "$FROTH_BASE_URL/embeddings" \
  -H "Authorization: Bearer $FROTH_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"YOUR_EMBEDDING_ALIAS","input":["First document","Second document"]}'
```

Use an administrator-approved embedding alias connected to an OpenAI-compatible embedding endpoint. Native Anthropic/native Ollama embedding paths are not implemented by those adapters; an Ollama compatible `/v1` connection may be used when supported. Supported input is text or a non-empty array of text; token-ID arrays and embedding streaming are unsupported. Verify vector dimension, normalization, distance metric and batching limits against your index/application before migrating RAG. Do not mix vectors from different embedding models in an existing index without a planned re-embedding/migration.

### Streaming

`stream:true` can return SSE, but **the current gateway buffers the upstream answer and validates output before sending chunks**. It is not real-time provider token streaming and does not provide true first-token latency. SDK consumers must tolerate the gateway's final usage/receipt chunk and `[DONE]` terminator. If the application depends on live interactive token delivery or Portkey-specific streaming events, that is a migration blocker until explicitly addressed.

### Limits and retries

| Behavior | Current contract |
|---|---|
| Chat content | Text system/user/assistant messages; no tool/function calls or image/audio content arrays |
| Incoming chat messages | Up to 100 messages before attached prompt rendering |
| Incoming JSON | Normally capped at 256 KiB |
| Provider response | Capped at 2 MiB |
| Outer gateway request deadline | 65 seconds; upstream attempt/client timeouts can be shorter |
| Config attempt timeout | 100–60,000 ms |
| Config retries | 0–3 additional attempts per provider, only explicit 429/503 responses |
| Backoff | 100 / 200 / 400 ms; no current `Retry-After` interpretation |
| Fallback | Configured fallback on eligible explicit rejection; not blind replay after an ambiguous network timeout |
| Quota | Requests/minute per key/config/**worker**, not one globally atomic quota across all workers |
| Cache | Exact match, worker-local; not semantic caching or a global shared response cache |
| Idempotency | No complete end-to-end idempotency-key service |

The SDK may retry automatically unless disabled. Start with `max_retries=0` / `maxRetries:0`, then agree any application retry policy with the gateway team. Do not retry policy/scope failures, invalid prompts or all 502/timeouts indiscriminately. A timeout does not prove the provider did no work; repeated calls may duplicate charges or answers.

A 75-second client timeout in examples is a starting integration setting slightly above the current gateway deadline, not a server-side extension or an application SLA. Check all application/proxy deadlines with the owning team. Rate/cache state differs by worker, so repeating an identical request may hit another worker and miss its cache. Do not use the cache as your authoritative business-state store.

## 8. Usage, costs and request tracing

For each successful call, capture only approved operational fields such as application request ID, alias, HTTP status, elapsed time, `frothai.request_id`, `frothai.trace_id`, cache outcome and reported input/output tokens. Do not log keys, auth headers or sensitive prompt/reply content just to debug the gateway.

```text
Application request ID: your own backend correlation ID
Gateway trace ID: response frothai.trace_id or X-Froth-Trace-ID
Gateway request ID: response frothai.request_id
```

On error paths, also check legacy `X-Plac-Trace-ID` if the Froth header/body field is absent.

Froth generates its own trace identifiers. There is no documented mapping of Portkey `x-portkey-trace-id`, `x-portkey-metadata`, `_user`, feedback or arbitrary application tags into retained Froth telemetry. Keep your application-to-Froth correlation mapping in approved application logs. Do not assume a supplied external header becomes searchable metadata.

### Find a request

1. Open **Request logs** and select the correct time range.
2. Filter/search by trace ID, alias/model, outcome, connection or key/worker as appropriate.
3. Open the execution receipt. Review input/output policy outcomes, primary/fallback attempts, stage durations, usage and cost state.
4. If the row is not visible immediately, allow telemetry publication to complete and verify the time range and your access grants.

Trace spans measure worker execution, not the complete client/network experience. They are not a full distributed tracing product or W3C/OpenTelemetry contract. Raw prompts/replies are excluded from retained traces. The Playground shows a current result while the page is open, but does not turn that text into a stored conversation history.

### Interpret costs correctly

- `usage.prompt_tokens` / `completion_tokens` are provider-reported or adapter-normalized counts, not a local tokenizer billing guarantee.
- A connection needs explicit input/output rates per million tokens for a cost estimate. Missing prices appear **Unpriced**, not free.
- `frothai.estimated_cost_usd` is an estimate, not a provider invoice.
- Cache-hit usage can replay the original token counts without a new upstream generation charge; do not sum cached counts as newly billed generation.
- Output policy blocks and failed/retried attempts can still incur provider usage. `cost_partial` signals incomplete accounting; failed attempts may not report tokens.

Use **Usage & spend** for filtered aggregate views. Key cards show a rolling 24-hour usage view. Event lists use cursor pagination; exporting the displayed page does not export all matching history.

## 9. Errors and troubleshooting

Read both HTTP status and the safe JSON `error.message` / `error.type` where present. Infrastructure can return non-JSON errors, so clients should handle that too. Guard blocks can return `guardrail_blocked`; upstream failures are sanitized and normally return `upstream_error` rather than the provider's full private error.

| Symptom / status | Developer action |
|---|---|
| 400 invalid input | Check body shape, text message roles, variables, unsupported tools/multimodal fields and supported operation |
| 401 | Check the issued/imported inference key, expiry, environment and worker sync; upstream provider keys do not authenticate Froth |
| 402 | Contact the gateway administrator: product entitlement prevents inference; not fixed with another model retry |
| 403 | Inspect error/trace: key scope, read-only access or a policy block; do not blindly retry |
| 404 alias / endpoint | Confirm published enabled alias, `/v1` exactly once, correct operation and connection access |
| 413 | Reduce body size; large RAG contexts must fit gateway and model limits |
| 429 | Respect the current config limit; coordinate retry/backoff. Worker-local quota is not a global spend limit |
| 502 `upstream_error` | Provider rejected/failed/timed out or returned an unsupported shape; share the trace with the gateway team |
| 503 | Worker/lease or gateway availability issue; capture time/status/trace and escalate; agree retries |
| TLS / connection failure | Confirm the approved URL/certificate/network access; do not disable production certificate verification |
| Playground succeeds, application fails | Compare alias, credentials/scope, variables, system/user messages, generation and stream settings |
| Missing tokens / Unpriced | Check provider usage reporting and configured prices with the config owner |
| Response takes longer than Portkey/direct call | Compare identical upstream, prompt/context, output limit, temperature, retries, cache, concurrency and streaming mode |

A provider's 401/429/503 may be sanitized into a gateway 502 after configured attempts; do not interpret all 502 as a gateway crash or all upstream 429 as a direct application quota response.

For a support ticket include environment/host (no key), application/version, UTC timestamp, alias, status/error type, gateway request/trace ID, request shape without sensitive values, expected/actual outcome and whether reproduction is safe. Share full inputs only through approved YTL channels when necessary. Never attach raw keys or a populated API-client environment.

## 10. Optional Platform API automation

Most applications need only inference. Use a **separate** personal platform token when an approved automation job must list/configure resources or read telemetry. It inherits the issuing user's live role/grants. AI keys cannot access these endpoints; platform tokens cannot administer MFA and cannot mint additional platform tokens.

| Operation | Endpoint |
|---|---|
| Confirm caller identity/grants | `GET /api/me` |
| List connections | `GET /api/providers` |
| List published configs | `GET /api/pipelines` |
| Create/update an allowed config | `POST /api/pipelines`, `PUT /api/pipelines/{id}` |
| Read/publish prompts | `GET/POST /api/prompts`, `PUT /api/prompts/{id}` |
| Read/create/edit guards | `GET/POST /api/guardrails`, `PUT /api/guardrails/{id}` |
| Issue/revoke permitted inference keys | `POST /api/keys`, `DELETE /api/keys/{id}` |
| Query requests | `GET /api/events` |
| Query aggregate usage | `GET /api/analytics` |
| Download management contract | `GET /api/openapi.json` |

Management base URL is the portal origin **without `/v1`**. Example read-only lookup:

```bash
curl --silent --show-error \
  'https://YOUR_FROTH_HOST/api/events?type=request&trace_id=YOUR_TRACE_ID&limit=1' \
  -H 'Authorization: Bearer YOUR_PLATFORM_TOKEN'
```

The event response is `{ "items": [...], ... }`, not a universal outer `data` wrapper. Use returned `next_cursor` as `cursor` for subsequent pages. Default limit is 50, maximum 500; time windows are capped at 366 days and access filters apply. See `platform-openapi.json` for request fields/statuses and the authenticated Admin API explorer for permitted calls. Catalog operations are real writes—review before executing. The contract is manually maintained; verify response shapes in your integration tests rather than assuming complete vendor API parity.

Do not build per-request create/update calls into your normal chat path. Config/prompt publication is a controlled management workflow; chat references an already published alias. Deleting referenced resources is blocked until dependencies are detached. Published prompt changes must be reviewed before updating config pins.

## 11. Migration acceptance and rollout

Complete these checks per application in a non-production environment, using approved synthetic/test data:

| Check | Pass criterion |
|---|---|
| Alias/key | Correct environment and allowed aliases discovered; disallowed alias/key fails safely |
| Basic chat | Text response parsed correctly; exact request/response shape handled |
| Prompt contract | Correct version, defaults, variables, message order and no duplicated question/system instruction |
| Generation | Effective output/token/temperature policy matches the approved config |
| Input/output policies | Known pass, redact and block cases verified; app handles 403 without retry loops |
| Embeddings / RAG | Required endpoint, vector dimension/model and index compatibility validated |
| Streaming | Application accepts buffered behavior, or the live-streaming gap is recorded as a blocker |
| Reliability | Timeout, quota, upstream failure, fallback and retry ownership tested |
| Observability | App request maps to Froth trace; token/cost semantics understood; secrets absent from logs |
| Permissions | Team can view only its permitted connections/traces and use approved keys |
| Feature parity | Every Portkey-specific dependency mapped or explicitly blocked/removed with approval |
| Rollback | Config switch back to Portkey remains possible until acceptance; avoid duplicating customer requests |

Use a feature flag/environment switch and a small controlled rollout. Record the application version, approved alias/config/prompt version, test date and owner. Do not send shadow traffic containing customer data to another provider/environment without approval; duplicate inference may incur cost and change data-handling obligations. Keep the existing Portkey integration until the owning teams sign off. No migration is complete solely because the first request returned 200.

### Current compatibility boundary

Supported: text chat, configured aliases, compatible embeddings, prompt variables/version pins, deterministic guards, configured eligible retries/fallback, weighted targets, exact worker-local cache, usage and custom request receipts.  
Not implemented as equivalent contracts: live provider streaming, tools/function calling, multimodal normalization, Responses API, native rerank, prompt-completion vendor endpoints, semantic cache, feedback/evaluation APIs, MCP gateway, arbitrary Portkey metadata propagation, global atomic rate/spend budgets or complete Portkey API parity.

## 12. Files in the developer pack

- `README.md` and `GUIDE.html`: this guide in editable and offline reading formats.
- `inference-openapi.json`: three public inference operations and the supported request/response shapes.
- `platform-openapi.json`: exact current gateway management contract, separate permissions/token.
- `MIGRATION-MAPPING.csv`: per-application Portkey-to-Froth review template.
- `examples/chat.py`, `chat.mjs`, `chat.sh`: plain HTTP clients with environment variables and trace/error handling.
- `examples/openai_chat.py`, `openai_chat.mjs`: OpenAI-compatible SDK starting points with automatic retries disabled.
- `examples/bruno/`: a no-secret Bruno collection for models, chat, variables and embeddings.
- `VERIFICATION.md`: what was checked, and what still needs YTL environment acceptance.

This pack contains no runtime deployment bundle, database dump, provider keys, application keys, customer request samples or private configuration. The gateway team must provide the approved host/alias/key and confirm per-application parity before cutover.
