# YTL RAG: migrate the supplied Portkey function to Froth AI Gateway

Prepared 4 December 2026. This is the optional native-client adaptation. For the preferred URL-only migration after updating Contabo, use [Portkey compatibility](PORTKEY-COMPATIBILITY.html) instead. This is an application integration recipe and tested client example. It does not activate or modify live connections, prompts or guardrails. Obtain approved aliases and the Froth URL/key from your gateway administrator.

## 1. Map the existing configuration

| Existing Portkey setting | Froth configuration |
| --- | --- |
| `provider: openai` | OpenAI-compatible connection using the OpenAI adapter |
| `custom_host: https://api.ilmu.ai/v1` | Connection base URL `https://api.ilmu.ai/v1` |
| `api_key` | ILMU credential stored in the connection; never shipped in the application |
| `override_params.model: ilmu-v3.1` | Connection upstream model `ilmu-v3.1` |
| `override_params.temperature: 0.2` | Model config `generation_overrides: {"temperature": 0.2}` |
| `x-portkey-config-id` | Send the selected Froth config alias in JSON `model` |
| `x-portkey-api-key` | `Authorization: Bearer <Froth inference key>` |
| `retry.attempts: 3` | `retry_attempts: 3` means three additional attempts, with differences below |
| Client-rendered optional `prompt_id` | Attach and pin the approved prompt version to a dedicated config alias |
| Input/output guardrail IDs | Map to verified Froth guardrail records of the correct stage; source IDs alone are insufficient |

Create two aliases sharing the same connection when the application sometimes supplies a prompt and sometimes does not:

- `ytl-rag-ilmu-v31-no-template`: no attached prompt, matching `prompt_id=None`.
- `ytl-rag-ilmu-v31-with-template`: attach the exact approved prompt and pin its version. Use a separate alias for each additional prompt/config combination.

These are proposed alias names, not confirmation they exist in your environment. Add them through Model configs or the Platform API using the existing API catalog. Do not put `model` inside `generation_overrides`: Froth selects the upstream model from the connection. Keep caching off unless explicitly approved; no token cap was supplied in the original function, so this client does not invent one.

## 2. Preserve message order

The execution order is:

1. Froth renders the config's pinned prompt and prepends its messages, if attached.
2. The client supplies the exact system message `KB Relevant context:\n{context}`.
3. The client appends the last six history entries.
4. The client appends the question, or the duplicate-ticket instruction.
5. Configured input guards run, followed by the provider call and output guards.

Do not render the same template again in the client: that duplicates instructions. Sending a `prompt_id` in an inference body does not select a prompt in the current Froth runtime. The adapter uses an exact source config ID + optional prompt ID mapping to choose a Froth alias instead. Unknown or ambiguous mappings fail locally before calling the gateway. Required prompt variables must be supplied using `variables`; the old helper passed `{}`, so confirm whether defaults satisfy the actual template.

RAG context is supplied by your application. Froth does not retrieve the KB, store conversation history, or enforce account ownership through the model's duplicate-ticket instruction. Continue enforcing account permissions in the application. Treat retrieved documents as untrusted data and retain the approved system instructions governing their use.

## 3. Use the prepared Python client

Install `requests` in your application's environment, following your dependency/version approval process. Copy `examples/ytl_rag_client.py` into your backend application and set backend-only environment variables:

```sh
export FROTH_BASE_URL='https://YOUR_APPROVED_FROTH_HOST/v1'
export FROTH_API_KEY='<inference-key-from-gateway-team>'
export FROTH_MODEL_ALIAS='ytl-rag-ilmu-v31-with-template'
```

New code can call the client directly:

```python
from ytl_rag_client import call_froth_llm

result = call_froth_llm(
    context=kb_context,
    question="How do I reset my VPN password?",
    model_alias="ytl-rag-ilmu-v31-with-template",
    history=[
        {"role": "user", "content": "I cannot connect."},
        {"role": "assistant", "content": "What error do you see?"},
    ],
    prompt_variables={},  # Supply actual variables required by your pinned template.
)
answer = result["choices"][0]["message"]["content"]
usage = result.get("usage", {})
receipt = result.get("frothai", {})
```

For existing call sites, copy `examples/ytl-portkey-to-froth-routes.example.json`, replace placeholders with actual source IDs and approved aliases, and set:

```sh
export FROTH_ROUTE_MAP_FILE='/absolute/path/to/approved-routes.json'
# Optional default if existing callers omit PORTKEY_CONFIG_ID:
export PORTKEY_CONFIG_ID='YOUR_PORTKEY_CONFIG_ID'
```

Then swap the implementation/import while keeping the call signature:

```python
from ytl_rag_client import call_portkey_llm

result = call_portkey_llm(
    context=kb_context,
    question=question,
    PORTKEY_CONFIG_ID=existing_config_id,
    history=history,
    prompt_id=existing_prompt_id,  # None selects the explicitly mapped no-template alias.
    is_duplicate_check=True,
    account_id=authorized_account_id,
)
```

The compatibility function name is only for migration: it sends no requests to Portkey and sends no Portkey headers. It returns the entire response dictionary on success. It raises typed errors on failure rather than mixing response dictionaries and framework `JSONResponse` objects. Update callers accordingly. At a FastAPI boundary, for example:

```python
from fastapi.responses import JSONResponse
from ytl_rag_client import FrothGatewayError

try:
    result = call_portkey_llm(context=kb_context, question=question,
                             PORTKEY_CONFIG_ID=existing_config_id,
                             prompt_id=existing_prompt_id)
except ValueError:
    return JSONResponse({"error": "Invalid request or integration mapping"}, status_code=400)
except FrothGatewayError as exc:
    # Application status mapping: gateway failures remain 502; transport timeout is 504.
    status = exc.status_code if exc.status_code in (400, 401, 403, 413, 429) else 502
    if str(exc) == "Gateway request timed out":
        status = 504
    return JSONResponse({"error": str(exc), "trace_id": exc.trace_id}, status_code=status)
return result
```

This client uses synchronous `requests`; use a synchronous FastAPI route or offload it to a thread when calling from an async route. Set an overall request budget at your application boundary. The `(5, 75)` requests timeout is connect/read timeout, not a total wall-clock deadline. There are no client retries and redirects are disabled. TLS verification stays enabled.

## 4. History and behavior corrections

Your original docstring says `[{"user": "...", "assistant": "..."}]`, but the loop reads only `role` and `content`; paired history is silently ignored. The replacement accepts both formats and Pydantic v1/v2 objects. The last-six-entry cutoff is preserved: six role/content entries are six messages; six pairs may produce twelve messages. Standardize your application's format before comparing outputs.

Empty questions and malformed history fail locally. History roles are restricted to user/assistant so stored history cannot inject new system messages. `english_query` remains unused, matching your original implementation. Duplicate-check text is unchanged, and without a truthy account ID the ordinary question is sent.

The sample does not log KB context, questions, account IDs, history, answers, keys or raw provider errors. It logs only status and a validated trace ID. The original payload/result logging should be removed from application code as well.

## 5. Retry and guardrail acceptance — required before cutover

Froth currently retries only upstream HTTP 429 and 503, with 100/200/400 ms backoff for three retries, per-attempt timeout and an outer gateway deadline. Portkey documents a broader default status list and different backoff. The same number `3` therefore does not establish policy equivalence. See [Portkey's automatic retry documentation](https://portkey.ai/docs/product/ai-gateway/automatic-retries). Avoid retrying the whole application call automatically; that can duplicate model execution and billing.

Source guardrail mapping still needs verification:

| Source guardrail | Required stage | Migration acceptance |
| --- | --- | --- |
| `pg-jailbr-c51cce` | Input | Verify the exact jailbreak rules/evaluator and actions |
| `pg-pii-ch-23376a` | Input | Verify PII types, languages, block/redact behavior and failure policy |
| `pg-jailbr-c51cce` | Output | Separate output-stage Froth record with verified equivalent behavior |

Do not substitute a simple regex or keyword check and describe it as equivalent jailbreak/PII coverage. Froth's built-in heuristics do not establish parity with these named Portkey guards. Imported guardrails marked as requiring integration must stay blocked until implemented and tested. This source snippet does not include the definitions or prompt content, so neither can be reconstructed from the IDs alone.

Use a reviewed acceptance set: ordinary RAG answer, empty context, both history formats, duplicate request, malicious instructions inside KB context, approved jailbreak/PII cases, output violations, missing prompt variables, wrong alias/key, upstream error and timeout. Confirm trace IDs, input/output token counts and guard decisions in Request logs. An output block can still consume tokens. Compare upstream model, complete prompt, generation parameters and token counts before comparing latency or answer quality.

## 6. Equivalent inference request for Bruno/cURL

Use POST to your approved gateway `/v1/chat/completions`, Bearer auth with a Froth inference key and JSON Content-Type:

```json
{
  "model": "ytl-rag-ilmu-v31-with-template",
  "temperature": 0.2,
  "stream": false,
  "variables": {},
  "messages": [
    {"role": "system", "content": "KB Relevant context:\nVPN password resets are available from the employee portal."},
    {"role": "user", "content": "How do I reset my VPN password?"}
  ]
}
```

The model alias must exist and be enabled, its connection must have a working credential, and the key must allow that alias. The response keeps `choices` and `usage`, with Froth execution evidence available through its receipt/logs. Model pricing must be configured before an estimated cost can be calculated; unknown pricing must not be treated as zero cost.
