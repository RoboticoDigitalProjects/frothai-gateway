# Froth AI Gateway — function tool calling update

8 December 2026 · AWS existing deployment · OpenAI-compatible chat completions

This adds function tool calling to the gateway runtime. It retains current provider credentials, application keys, config/prompt IDs, business settings, license, database, TLS and any separately mounted MFA portal. The updater compiles the new Go executable into the **current running runtime image's OS layers**; it does not upgrade OS packages or apply the deferred security refresh. It does not automatically enable disabled configs, clear moderation blockers or execute functions.

## Install by uploading the small source archive

Upload the `.tgz` and `.sha256` to `/opt/froth-deploy` through your existing approved transfer process. On AWS as root:

```bash
cd /opt/froth-deploy
sha256sum -c frothai-tool-calling-update-20261208.tgz.sha256
mkdir -p tool-calling-update-20261208
tar -xzf frothai-tool-calling-update-20261208.tgz -C tool-calling-update-20261208
cd tool-calling-update-20261208/froth-tool-calling-update
sha256sum -c SHA256SUMS
python3 install-aws.py --deployment /opt/froth-deploy/frothai-gateway
```

Alternatively open the supplied COPY-PASTE HTML page and copy its complete block into the AWS root terminal. It carries the same checksummed package; no archive upload is needed.

Allow a short maintenance window for the Admin Portal restart and rolling worker changes. The database is **not** restarted or restored. Workers are temporarily removed from the local proxy's upstream list one at a time; an unexpected proxy layout causes a safe preflight refusal. Tool calls should be tested only after both workers have been updated. Image build dependencies need outbound Docker/Go module access. The build runs Go tests before activation.

The updater takes a recovery backup, records prior runtime image IDs/source and proxy configuration, builds a new runtime image, refreshes the control plane and both workers, restores the original proxy configuration, and verifies TLS readiness, matching worker revisions and the `openai-functions-v1` capability on all three runtimes. It checks that the database container did not change. Failed activation attempts restore the previous image/source and proxy configuration; they do not delete volumes or restore over your database.

The Compose wrapper and any MFA portal overlay are preserved. The existing local runtime image tags now refer to the updated executable, and runtime source is copied into the deployment for future builds. Prior images are retained using a timestamped `frothai-toolcall-base` tag and the rollback record.

## Test the real application payload

Use the **gateway application key**, not a provider key or Admin UI password. The test prompts privately and omits raw outputs/keys from its report:

```bash
python3 test_tool_calling.py \
  --base-url https://frothaigw.roboticodigital.com \
  --config-id pc-crm-co-951e30 \
  --stream
```

The first call sends your `detect_intent` schema and forced function choice. The second appends the assistant's returned `tool_calls` and matching `role: "tool"` result, then requests a final text answer with `tool_choice: "none"`. `--stream` adds one buffered-SSE check. These are two model calls by default or three with streaming enabled. Test data is synthetic. The script supplies a fixed test result; it never executes model-generated commands or functions.

`examples/detect-intent.json` is your exact supplied body. In Postman retain:

- URL: `https://frothaigw.roboticodigital.com/v1/chat/completions`
- `Content-Type: application/json`
- `x-portkey-api-key: <existing application key>`
- `x-portkey-config-id: pc-crm-co-951e30`

`x-portkey-config` and Bearer inference authentication remain supported. An enabled config and connection with the correct credentials/scopes are still required. A disabled or moderation-blocked config is a separate issue; this runtime update deliberately does not alter its policy. If that config has been recreated manually, keep its intended alias/ID mapping and verify key scope.

Expected first response:

```json
{
  "choices": [{
    "index": 0,
    "message": {
      "role": "assistant",
      "content": null,
      "tool_calls": [{
        "id": "call_example",
        "type": "function",
        "function": {
          "name": "detect_intent",
          "arguments": "{\"intent\":\"comparison\",\"entities\":[\"prepaid\",\"postpaid\"]}"
        }
      }]
    },
    "finish_reason": "tool_calls"
  }],
  "usage": {"prompt_tokens": 30, "completion_tokens": 25},
  "frothai": {"trace_id": "..."}
}
```

Values are illustrative. `function.arguments` is a JSON **string**. The application must parse/validate arguments, dispatch only allowlisted functions, then submit each result using the original `tool_call_id`. Froth does not execute your business functions or connect to MCP automatically. A forced tool choice asks the model to classify into the arguments; `content: null` is a valid successful response and should not be treated as an empty-answer error.

## Supported scope

- Function definitions, `strict` and JSON Schema pass through without schema translation.
- `tool_choice`: `auto`, `none`, `required`, or the supplied named function object.
- `parallel_tool_calls`: boolean, with multiple returned function calls preserved when allowed.
- Text user/system/assistant messages; assistant text or null content with tool calls; text tool results with matching call IDs. The gateway validates history association and requires pending results before the next model request.
- ILMU/custom OpenAI-compatible connections, OpenAI and the existing Gemini OpenAI-compatible adapter. Native Anthropic and native Ollama tool translation remain unsupported; Ollama's `/v1` endpoint can use the OpenAI adapter when its model supports tools.
- JSON and validated buffered SSE responses. SSE preserves tool IDs, function names, arguments and `finish_reason: "tool_calls"`. This does not add live upstream token streaming.

Not added: legacy `functions`/`function_call`, custom non-function tools, multimodal messages, native provider tool translations, automatic function execution or full agent/MCP orchestration. Support also depends on the selected upstream model/server honoring function calls. A gateway cannot add model-side capability. Some self-hosted servers require appropriate tool parser/chat-template settings; a provider failure must be diagnosed separately from a gateway request-validation failure.

## Policies, caching and telemetry

Input policies inspect message text, tool results, historical tool arguments and declared tool definitions. Definitions are a protocol contract: a policy that would redact a declaration blocks it instead of silently modifying the contract. Output policies inspect text and every returned tool's arguments. Argument redaction is allowed only when the resulting JSON remains valid and retains its keys/container/type structure; otherwise the response is blocked. Unmodified model argument strings are preserved for the application's own schema/JSON validation.

Tool-bearing requests and continuations bypass the exact-response cache to avoid replaying cached tool IDs/results. Existing ordinary text cache behavior remains unchanged. Usage/trace receipts remain available and request events include tool-definition/call counts. Raw schemas, arguments, tool results and model output are not added to request logs. This does not claim semantic moderation parity for previously blocked Portkey imports.

## Verify installation

```bash
cd /opt/froth-deploy/frothai-gateway
python3 scripts/install-aws-production.py verify
curl --cacert certs/ca.crt https://127.0.0.1:8134/_froth/ready
curl --cacert certs/ca.crt https://127.0.0.1:8144/_froth/ready
curl https://frothaigw.roboticodigital.com/api/deployment
```

Look for `"tool_calling":"openai-functions-v1"` on both workers and the deployment metadata. Then check each test's trace in the Admin Portal, including tokens and tool-call counts where displayed. Existing screens may show these new metadata fields only in JSON detail; no UI redesign is included.

## Deferred security patches and rollback

The older staged security images were built before this feature. Applying them unchanged could remove tool calling. After successful activation the updater marks their previous scan/smoke approvals stale; the deferred refresh must be rebuilt from the **current feature runtime**, rescanned and smoke-tested before Friday's maintenance. No OS patches are applied by this feature installer.

The updater prints `/opt/froth-deploy/frothai-gateway/backups/tool-calling-TIMESTAMP-PID`. Its `rollback.json` records the old image ID and runtime tags; the previous source and Caddyfile are retained there. On a later manual rollback, pause new tool-dependent requests first, retag those runtime tags to the recorded old image, restore the old runtime source and roll the three application components using the production wrapper. Restore proxy configuration if altered. **Never run `down -v`, delete volumes or restore the database as an image rollback.** An older image will again reject tool calls, so coordinate application behavior before rollback.

## Validation and limits

Automated tests cover the supplied body through the HTTP handler using legacy headers/config mapping; null tool-call content; function result continuation; malformed request/provider responses; parallel control; guardrail blocking/redaction; cache bypass; SSE tool chunks; usage and traces. A mock model proves gateway behavior; it does not prove production ILMU's tool parser configuration. Run the included authenticated acceptance script against AWS after installation. Preparation does not deploy the feature to AWS.

Reference contract: https://developers.openai.com/api/reference/resources/chat
