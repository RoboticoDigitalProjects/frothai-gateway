# Froth AI Gateway — Postman on your MacBook

Prepared 4 December 2026. Collection format: Postman v2.1; 70 requests. Target: https://frothaigw.placsoft.in . No real credentials are included.

## Import

1. Open Postman desktop on the MacBook and select Import.
2. Import `Froth-AI-Gateway.postman_collection.json` and `Froth-Contabo.postman_environment.json`.
3. Select environment **Froth Contabo — private local values**.
4. Keep TLS certificate verification enabled. Base URL is the HTTPS origin, without `/v1` or trailing slash; requests add the correct path.
5. Start with folder **01 Public checks**. It requires no credentials and makes no model calls.

## Environment values

| Variable | What to enter |
| --- | --- |
| `base_url` | Already set to https://frothaigw.placsoft.in |
| `inference_key` | Existing Portkey application key imported into Froth, or a valid Froth inference key |
| `platform_token` | Personal Platform API token for management operations; not an inference/provider key |
| `config_id` | Source Portkey config ID, Froth config ID or alias. Initially `ilmu-v3-1-test`, the enabled connection-test config |
| `prompt_id` | Actual imported Portkey prompt source ID or Froth prompt record ID |
| `prompt_variables` | JSON object of the selected prompt's required variables; initially `{}` |
| `rendered_messages` | For manual render-then-chat, copy `data.messages` from render here as a JSON array. Initially `[]` |
| `rag_context`, `question`, `history` | Synthetic RAG input; history must be a JSON array of role/content messages. Last six messages are sent |
| `duplicate_check`, `account_id` | Optional duplicate-ticket path; default false/empty |
| `service_id` | Froth connection record ID for scoped key import; a model name is not this ID |
| `embedding_config_id`, `embedding_model` | Separate enabled embedding configuration and model; do not use the chat config |
| `resource_id` | Explicit ID for the particular management edit/delete being tested; deliberately blank by default |

Enter secrets privately. Masking a variable is not encryption or a guarantee against Postman workspace/cloud synchronization. Use your organization's approved local/secret storage workflow; do not share/export an environment or collection after adding credentials, context, history or rendered prompts. The supplied files contain no secrets. Responses can include prompt text or newly issued credentials: do not share screenshots/logs indiscriminately.

## Recommended sequence

1. Run **01 Public checks**.
2. Obtain a personal Platform API token through your approved signed-in portal/account workflow. Set `platform_token` and test selected reads from **04 Platform read-only catalog**.
3. If retaining a Portkey application key, put it in `inference_key`, select its Froth `service_id`, set `allow_credential_changes=true`, then send only **Import existing application key** in folder 03. Immediately reset the flag to false. This creates an independent Froth credential for 365 days. Existing/revoked keys return 409; they are not reactivated. Allow a few seconds for both workers to synchronize.
4. In folder 02, send **List permitted model configs**.
5. Set `prompt_id` and `prompt_variables`, then send **Render existing prompt**. Check HTTP 200 and `data.messages`; compare the correct published source prompt/version privately. No LLM is called.
6. Copy the returned messages into the private `rendered_messages` variable when testing the original client-rendered prompt flow. Leaving `[]` tests the original no-template path. No prompt bodies are copied into persistent variables automatically.
7. Set `allow_model_calls=true` and send only **RAG chat — existing config ID header**. Reset the flag to false afterward. The request builds the rendered-prefix/context/history/question sequence and sends the existing config header. It asks for 80 output tokens, but config overrides can supersede that limit.
8. A successful chat saves only `last_trace_id` and `last_request_id`. Wait a few seconds, then use folder 07 to find the persisted trace with `platform_token`.

Chat tests check choices, usage and Froth trace presence. An HTTP 200 response alone does not establish prompt/guardrail parity or answer correctness. Embeddings requires its own approved provider/config; it is not validated by a successful chat.

## Folder guide and write gates

| Folder | Purpose | Required switch |
| --- | --- | --- |
| 01 | Public HTTPS/auth checks | None |
| 02 | Models, render, RAG chat, embeddings, management denial | `allow_model_calls=true` for chat/embeddings only |
| 03 | Import existing application key | `allow_credential_changes=true` |
| 04 | All documented management GET operations outside account/security flows | None; requires Platform API token |
| 05 | Management create/update/delete templates | `allow_admin_writes=true`; review every body and ID |
| 06 | Login, MFA, session and personal token operations | `allow_login=true` for login; credential writes require `allow_credential_changes=true` |
| 07 | Lookup last chat trace | None; requires successful chat and Platform API token |

Do not run the entire collection against production with write/credential flags enabled. Run public/read-only folders separately and send intentional writes individually. Postman scripts use `pm.execution.skipRequest()` for operations that are not enabled; use a current Postman version. A skipped request is NOT a passed endpoint test. Calls are real operations, not a mock API.

Management bodies are generated from the checked-in OpenAPI examples. Replace placeholders and supply required fields from the live Admin API catalog. Some schemas are permissive and examples incomplete; the collection does not invent role/MFA/license/provider settings. Be particularly careful with DELETE operations: the generic resource ID variable is shared across templates, so set it for each selected operation.

## Login and MFA

Folder 06 has an optional login request. Set `login_email`, `login_password` and, when required, six-digit `totp_code`. Enable `allow_login` only for that request. Login stores a returned `session_token`; if the response has `mfa_required`, enter a current code and resend before a session exists. Clear password/code fields after use.

Session-only requests in folder 06 use `session_token`, including platform-token creation and MFA operations. Management folders use the separate `platform_token`; login does not automatically issue that personal token. Recovery-code login and detailed MFA operations must be populated deliberately from the live schema. No MFA setup/reset/disable is run automatically.

## Findings from live validation

The portal and ILMU Playground call were validated on 4 December. However, all four inference keys visible at that time were revoked. CRM config `pc-crm-co-951e30` remains disabled because its content moderation integration is unresolved. Do not enable it or remove guards just to pass a test. `ilmu-v3-1-test` is a connection test, not production CRM policy parity.

The compatibility update implements the supplied text-RAG flow; arbitrary Portkey SDK calls, semantic guardrails, tools, native rerank and real-time token streaming are not implied. Full validation details are in the separately supplied compatibility test kit.

## Verification of these files

Generated JSON parsed successfully. Every embedded Postman JavaScript script passed a syntax check. Offline checks validated secret blanks, disabled write/model defaults, RAG message construction/newlines and duplicate-ticket construction. No Postman application/Runner execution or administrative write was performed while generating the collection.

## Exact YTL requests supplied after initial validation

Folder **02b Exact YTL Portkey examples** preserves the two request bodies and header forms supplied by YTL. Only the origin becomes Froth. The provided real key is not included; enter the approved imported credential privately as `inference_key`.

- Prompt: `pp-crm-search-f9bade`, legacy key header, body `max_tokens:1000` and `presence_penalty:0.2`.
- Chat: Bearer application key, `x-portkey-config: pc-kb-que-2ad49a`, model `ILMU-text`, temperature 0.7 and the exact supplied messages. This request omits a token cap to preserve the source body; the explicit model-call switch is required.

Current behavior and migration decisions are recorded: `pc-kb-que-2ad49a` was initially disabled because source semantic cache (432000 seconds) is unsupported. It was subsequently enabled at revision 12 following the user request, with caching explicitly disabled and the source settings retained as metadata. The live smoke test and application-owner chat test succeeded. Its imported connection selects `ilmu-v3.1`. Rendering currently returns messages only; top-level generation fields in the render request are ignored, not enforced on a later chat. If the application reads generation fields from Portkey's render response, that response contract still needs implementation/acceptance. These two new requests were syntax/structure checked, not executed against the live service.

A connection-scoped key must be authorized to render the selected prompt as well as invoke the chat connection. These imported resources may belong to different connections. A company-wide key can access company prompts, but broaden scope only through an explicit administrator decision; a key imported for one unrelated connection can correctly receive 403.
