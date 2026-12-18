# Froth AI Gateway — Platform API catalog

4 December 2026 · Generated from the checked-in management OpenAPI contract.

Use the portal origin without `/v1`. Authenticate with a portal session or a personal Platform API Bearer token; public authentication endpoints are marked below. Role/grant checks still apply. Inference keys cannot manage resources. This catalog describes documented operations, not private internal worker protocols.

For inference, prompt rendering and config headers, read [Portkey compatibility](PORTKEY-COMPATIBILITY.html). For full request constraints and security declarations, use `platform-openapi.json` and the live authenticated `/api/openapi.json`. Schemas are manually maintained and may omit runtime constraints; test your integration against the target deployment.

## Operations by module

## Authentication

### POST /api/auth/login

Sign in and obtain a portal session (JSON token and HttpOnly cookie)

Authentication: public or special authentication flow.

Body: `application/json`.

Example:

```json
{
  "email": "admin@your-company.com",
  "password": "YOUR_PASSWORD"
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "email": {
      "type": "string"
    },
    "password": {
      "type": "string"
    },
    "code": {
      "type": "string",
      "description": "Six-digit TOTP when MFA is enabled."
    },
    "recovery_code": {
      "type": "string",
      "description": "One-time recovery code instead of code."
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Session issued only after all factors pass, or mfa_required:true without a token/cookie. Resubmit email/password plus code or recovery_code. |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### POST /api/auth/logout

Revoke portal session

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### POST /api/auth/join

Accept an invitation and establish a company session

Authentication: public or special authentication flow.

Body: `application/json`.

Example:

```json
{
  "name": "Your name",
  "email": "invited@your-company.com",
  "password": "YOUR_PASSWORD",
  "token": "YOUR_INVITATION_TOKEN"
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "name": {
      "type": "string"
    },
    "email": {
      "type": "string"
    },
    "password": {
      "type": "string"
    },
    "token": {
      "type": "string"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### GET /api/me

Read your identity, role and connection permissions

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |

## Connections

### GET /api/providers

List provider connections

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/providers

Create a provider connection

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "name": "OpenAI connection",
  "vendor": "openai",
  "adapter": "openai",
  "base_url": "https://api.openai.com/v1",
  "model": "YOUR_MODEL_ID",
  "api_key": "YOUR_PROVIDER_KEY",
  "enabled": false
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "name": {
      "type": "string"
    },
    "vendor": {
      "type": "string"
    },
    "adapter": {
      "type": "string"
    },
    "base_url": {
      "type": "string"
    },
    "model": {
      "type": "string"
    },
    "api_key": {
      "type": "string"
    },
    "enabled": {
      "type": "boolean"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |
| 201 | Created. Credentials or invitation secrets, when issued, are shown once. |

### PUT /api/providers/{id}

Update a provider connection

Use the resource schema shown in the portal forms. Configuration references are validated in the company scope.

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

Body: `application/json`.

Example:

```json
{
  "enabled": false
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "enabled": {
      "type": "boolean"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### DELETE /api/providers/{id}

Delete a provider connection

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

## Model configs

### GET /api/pipelines

List model configurations

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/pipelines

Create a model configuration

 AI config supports strategy single/loadbalance, targets [{provider_id,weight}], retry_attempts (0–3), attempt_timeout_ms (100–60000), generation_defaults (numeric generation parameters), and explicit prompt_version. See docs/AI-WORKFLOWS.md for execution and failure semantics.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "name": "Assistant configuration",
  "alias": "assistant",
  "provider_id": "YOUR_CONNECTION_ID",
  "enabled": false,
  "strategy": "single",
  "guardrail_ids": [],
  "retry_attempts": 0,
  "rpm": 60,
  "cache_enabled": false,
  "generation_defaults": {
    "max_tokens": 300,
    "temperature": 0.2
  }
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "name": {
      "type": "string"
    },
    "alias": {
      "type": "string"
    },
    "provider_id": {
      "type": "string"
    },
    "enabled": {
      "type": "boolean"
    },
    "strategy": {
      "type": "string"
    },
    "guardrail_ids": {
      "type": "array",
      "items": {
        "type": "string"
      }
    },
    "retry_attempts": {
      "type": "integer"
    },
    "rpm": {
      "type": "integer"
    },
    "cache_enabled": {
      "type": "boolean"
    },
    "generation_defaults": {
      "type": "object"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |
| 201 | Created. Credentials or invitation secrets, when issued, are shown once. |

### PUT /api/pipelines/{id}

Update a model configuration

Use the resource schema shown in the portal forms. Configuration references are validated in the company scope. AI config supports strategy single/loadbalance, targets [{provider_id,weight}], retry_attempts (0–3), attempt_timeout_ms (100–60000), generation_defaults (numeric generation parameters), and explicit prompt_version. See docs/AI-WORKFLOWS.md for execution and failure semantics.

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

Body: `application/json`.

Example:

```json
{
  "enabled": false
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "enabled": {
      "type": "boolean"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### DELETE /api/pipelines/{id}

Delete a model configuration

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

## Prompts

### GET /api/prompts

List prompt templates

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/prompts

Create a prompt template

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "name": "Helpful assistant",
  "template": "You are a helpful assistant for {{team}}.",
  "variables": {
    "team": "Support"
  }
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "name": {
      "type": "string"
    },
    "template": {
      "type": "string"
    },
    "variables": {
      "type": "object"
    },
    "owner_service_id": {
      "type": "string",
      "description": "AI connection scope. Required for scoped Users; omit for an administrator-managed shared resource."
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |
| 201 | Created. Credentials or invitation secrets, when issued, are shown once. |

### PUT /api/prompts/{id}

Update a prompt template

Use the resource schema shown in the portal forms. Configuration references are validated in the company scope.

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

Body: `application/json`.

Example:

```json
{
  "name": "Helpful assistant",
  "template": "You are a helpful assistant for {{team}}.",
  "variables": {
    "team": "Support"
  }
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "name": {
      "type": "string"
    },
    "template": {
      "type": "string"
    },
    "variables": {
      "type": "object"
    },
    "owner_service_id": {
      "type": "string",
      "description": "AI connection scope. Required for scoped Users; omit for an administrator-managed shared resource."
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### DELETE /api/prompts/{id}

Delete a prompt template

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

## Guardrails

### GET /api/guardrails

List guardrails

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/guardrails

Create a guardrail

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "name": "Block test phrase",
  "plugin": "contains",
  "pattern": "FROTH_BLOCK_TEST",
  "stage": "input",
  "action": "block",
  "enabled": true
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "name": {
      "type": "string"
    },
    "plugin": {
      "type": "string"
    },
    "pattern": {
      "type": "string"
    },
    "stage": {
      "type": "string"
    },
    "action": {
      "type": "string"
    },
    "enabled": {
      "type": "boolean"
    },
    "owner_service_id": {
      "type": "string",
      "description": "AI connection scope. Required for scoped Users; omit for an administrator-managed shared resource."
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |
| 201 | Created. Credentials or invitation secrets, when issued, are shown once. |

### PUT /api/guardrails/{id}

Update a guardrail

Use the resource schema shown in the portal forms. Configuration references are validated in the company scope.

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

Body: `application/json`.

Example:

```json
{
  "enabled": false
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "enabled": {
      "type": "boolean"
    },
    "owner_service_id": {
      "type": "string",
      "description": "AI connection scope. Required for scoped Users; omit for an administrator-managed shared resource."
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### DELETE /api/guardrails/{id}

Delete a guardrail

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### GET /api/plugins

List built-in AI guardrail check types

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Available checks with IDs and descriptions |
| 401 | Authentication required |

## AI keys

### GET /api/keys

List AI inference keys

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/keys

Create a AI inference key

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "name": "Application key",
  "service_id": "YOUR_CONNECTION_ID",
  "expires_days": 30
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "name": {
      "type": "string"
    },
    "service_id": {
      "type": "string"
    },
    "expires_days": {
      "type": "integer"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |
| 201 | Created. Credentials or invitation secrets, when issued, are shown once. |

### DELETE /api/keys/{id}

Revoke an AI inference key

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/keys/import

Import an existing application inference key (Admin or Super Admin only)

Preserves a legacy application key for URL-only migration. Stores only its SHA-256 digest. Does not return the key. Existing/revoked keys cannot be reimported. Worker synchronization is required before use.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "name": "YTL RAG application",
  "api_key": "ENTER_EXISTING_KEY_PRIVATELY",
  "service_id": "YOUR_CONNECTION_ID",
  "expires_days": 365
}
```

Request schema:

```json
{
  "type": "object",
  "required": [
    "name",
    "api_key"
  ],
  "properties": {
    "name": {
      "type": "string"
    },
    "api_key": {
      "type": "string",
      "format": "password",
      "minLength": 16,
      "maxLength": 4096
    },
    "service_id": {
      "type": "string"
    },
    "expires_days": {
      "type": "integer",
      "minimum": 1,
      "maximum": 365,
      "default": 365
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 201 | Imported; response contains id, name, expiry and scope, never the key |
| 400 | Invalid key, expiry or scope |
| 401 | Authentication required |
| 403 | Platform administrator required |
| 409 | Key already registered |

## Workers

### GET /api/workers

List worker identities, health and synchronization status

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/workers

Register a worker and issue its one-time node token

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "id": "runtime-c",
  "url": "https://runtime-c:8080"
}
```

Request schema:

```json
{
  "type": "object",
  "required": [
    "id",
    "url"
  ],
  "properties": {
    "id": {
      "type": "string",
      "example": "runtime-c"
    },
    "url": {
      "type": "string",
      "format": "uri",
      "example": "https://runtime-c:8080"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |
| 201 | Created. Credentials or invitation secrets, when issued, are shown once. |

### PUT /api/workers/{id}

Enable or disable a worker identity and lease renewal

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

Body: `application/json`.

Example:

```json
{
  "enabled": false
}
```

Request schema:

```json
{
  "type": "object",
  "required": [
    "enabled"
  ],
  "properties": {
    "enabled": {
      "type": "boolean"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### GET /api/nodes

Read company nodes

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

## Branding

### GET /api/branding

Read portal branding

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### PUT /api/branding

Update portal branding

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

### DELETE /api/branding

Reset branding to deployment defaults

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/branding/logo

Upload a validated PNG/JPEG/GIF logo, up to 2 MiB

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `multipart/form-data`.

Request schema:

```json
{
  "type": "object",
  "required": [
    "image"
  ],
  "properties": {
    "image": {
      "type": "string",
      "format": "binary"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

## Playground

### POST /api/playground

Execute an AI Config through a healthy shared worker

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "model": "YOUR_MODEL_ALIAS",
  "messages": [
    {
      "role": "user",
      "content": "Explain a VPN in two sentences."
    }
  ],
  "variables": {},
  "stream": false
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "model": {
      "type": "string"
    },
    "messages": {
      "type": "array",
      "items": {
        "type": "object"
      }
    },
    "variables": {
      "type": "object"
    },
    "stream": {
      "type": "boolean"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |

## Observability

### GET /api/events

Read company events

Queries persisted telemetry with role/service grants enforced. Maximum selected window is 366 days. Cursor-paginated events; total covers the full filtered window.

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| from | query | False | `{"type": "integer"}` |
| to | query | False | `{"type": "integer"}` |
| service_id | query | False | `{"type": "string"}` |
| pipeline | query | False | `{"type": "string"}` |
| model | query | False | `{"type": "string"}` |
| node | query | False | `{"type": "string"}` |
| key_label | query | False | `{"type": "string"}` |
| cache | query | False | `{"type": "string"}` |
| trace_id | query | False | `{"type": "string"}` |
| q | query | False | `{"type": "string"}` |
| status | query | False | `{"type": "string"}` |
| min_ms | query | False | `{"type": "number"}` |
| type | query | False | `{"type": "string", "enum": ["request", "audit", "all"]}` |
| limit | query | False | `{"type": "integer", "minimum": 1, "maximum": 500, "default": 50}` |
| cursor | query | False | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### GET /api/analytics

Read company analytics

Queries persisted telemetry with role/service grants enforced. Maximum selected window is 366 days. Full-window SQL aggregation, not limited to a list page. Includes p50/p95/p99, tokens, priced/unpriced counts, model breakdown and timeseries.

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| from | query | False | `{"type": "integer"}` |
| to | query | False | `{"type": "integer"}` |
| service_id | query | False | `{"type": "string"}` |
| pipeline | query | False | `{"type": "string"}` |
| model | query | False | `{"type": "string"}` |
| node | query | False | `{"type": "string"}` |
| key_label | query | False | `{"type": "string"}` |
| cache | query | False | `{"type": "string"}` |
| trace_id | query | False | `{"type": "string"}` |
| q | query | False | `{"type": "string"}` |
| status | query | False | `{"type": "string"}` |
| min_ms | query | False | `{"type": "number"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

## Users and roles

### GET /api/members

Read company members

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### POST /api/invitations

Create a one-use company invitation

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "email": "colleague@your-company.com",
  "role": "user"
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true,
  "properties": {
    "email": {
      "type": "string"
    },
    "role": {
      "type": "string"
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |
| 400 | Invalid input |
| 201 | Created. Credentials or invitation secrets, when issued, are shown once. |

### GET /api/invitations

List pending user invitations

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |

### DELETE /api/members/{id}

Remove membership and revoke serving credentials at worker sync

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role |

### GET /api/service-access

List member connection grants (Admin or Super Admin)

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | items of user_id, service_id, service_type and access |
| 403 | Administrator required |

### PUT /api/service-access

Assign role and connection grants; only Super Admin manages Admins

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Request schema:

```json
{
  "type": "object",
  "required": [
    "user_id",
    "role",
    "grants"
  ],
  "properties": {
    "user_id": {
      "type": "string"
    },
    "role": {
      "type": "string",
      "enum": [
        "user",
        "admin",
        "developer",
        "viewer"
      ],
      "description": "Use user or admin; developer/viewer retained for compatibility"
    },
    "grants": {
      "type": "array",
      "items": {
        "type": "object",
        "required": [
          "service_id",
          "service_type",
          "access"
        ],
        "properties": {
          "service_id": {
            "type": "string"
          },
          "service_type": {
            "type": "string",
            "enum": [
              "ai"
            ]
          },
          "access": {
            "type": "string",
            "enum": [
              "ro",
              "rw"
            ]
          }
        }
      }
    }
  }
}
```

| Status | Meaning |
| --- | --- |
| 200 | Permissions updated and existing AI keys revoked |
| 403 | Insufficient authority |
| 409 | Super Admin is protected |
| 400 | Invalid input |

### DELETE /api/invitations/{id}

Revoke a pending invitation; Admin invitations require Super Admin

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Revoked |
| 403 | Insufficient authority |
| 404 | Invitation not found |

### POST /api/invitations/accept

Accept an invitation for your authenticated account

For an existing authenticated account. New users should use /api/auth/join.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "token": "YOUR_INVITATION_TOKEN"
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |
| 400 | Invalid input |

## Migration

### GET /api/migrations

Read imported inventory mapping and blockers

Company administrators only. Reports include captured source version mapping, unverified model catalog entries and connection setup requirements.

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Migration reports |
| 403 | Administrator required |

## Licensing

### GET /api/license

Read installed license, enforcement and expiry status

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | License status and verified claims; invalid or expired licenses return status invalid without blocking management |
| 401 | Platform authentication required |

## Platform

### GET /api/deployment

Read deployment mode and initialization status

Authentication: public or special authentication flow.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |

### GET /api/company

Read company details and your permissions

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |

### PUT /api/company

Update company display name

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "name": "Your company"
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |
| 400 | Invalid input |

## Platform tokens

### GET /api/platform-tokens

List your Platform API automation tokens

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |

### POST /api/platform-tokens

Create a personal automation token

Requires a signed-in session. The secret is returned once. Tokens inherit your live role and grants; they cannot invoke the data plane.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Example:

```json
{
  "name": "Administration automation",
  "expires_days": 30
}
```

Request schema:

```json
{
  "type": "object",
  "additionalProperties": true
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |
| 400 | Invalid input |
| 201 | Created. Credentials or invitation secrets, when issued, are shown once. |

### DELETE /api/platform-tokens/{id}

Revoke one of your Platform API automation tokens

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Parameter | Location | Required | Schema |
| --- | --- | --- | --- |
| id | path | True | `{"type": "string"}` |

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 401 | Authentication required |
| 403 | Insufficient role or connection grant |

## Account security

### GET /api/auth/mfa

Read your MFA status

Interactive portal session required. Automation tokens and AI keys cannot access MFA settings. No passwords, codes or seeds are written to audit events. Mutations revoke other browser sessions; member reset revokes all target browser sessions. MFA is per-user and opt-in.

Authentication: portal session or permitted Platform API token; see operation restrictions.

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 400 | Invalid or expired enrollment |
| 401 | Password/factor verification failed |
| 403 | Interactive session / role required |
| 409 | MFA state conflict |
| 429 | Verification attempts limited |

### POST /api/auth/mfa/setup

Start authenticator enrollment (10 minute expiry)

Interactive portal session required. Automation tokens and AI keys cannot access MFA settings. No passwords, codes or seeds are written to audit events. Mutations revoke other browser sessions; member reset revokes all target browser sessions. MFA is per-user and opt-in.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Request schema:

```json
{
  "type": "object",
  "properties": {
    "password": {
      "type": "string"
    }
  },
  "required": [
    "password"
  ]
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 400 | Invalid or expired enrollment |
| 401 | Password/factor verification failed |
| 403 | Interactive session / role required |
| 409 | MFA state conflict |
| 429 | Verification attempts limited |

### POST /api/auth/mfa/enable

Verify enrollment; return recovery codes once

Interactive portal session required. Automation tokens and AI keys cannot access MFA settings. No passwords, codes or seeds are written to audit events. Mutations revoke other browser sessions; member reset revokes all target browser sessions. MFA is per-user and opt-in.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Request schema:

```json
{
  "type": "object",
  "properties": {
    "password": {
      "type": "string"
    },
    "code": {
      "type": "string"
    }
  },
  "required": [
    "password",
    "code"
  ]
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 400 | Invalid or expired enrollment |
| 401 | Password/factor verification failed |
| 403 | Interactive session / role required |
| 409 | MFA state conflict |
| 429 | Verification attempts limited |

### POST /api/auth/mfa/disable

Disable MFA after password and second-factor verification

Interactive portal session required. Automation tokens and AI keys cannot access MFA settings. No passwords, codes or seeds are written to audit events. Mutations revoke other browser sessions; member reset revokes all target browser sessions. MFA is per-user and opt-in.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Request schema:

```json
{
  "type": "object",
  "properties": {
    "password": {
      "type": "string"
    },
    "code": {
      "type": "string"
    },
    "recovery_code": {
      "type": "string"
    }
  },
  "required": [
    "password"
  ]
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 400 | Invalid or expired enrollment |
| 401 | Password/factor verification failed |
| 403 | Interactive session / role required |
| 409 | MFA state conflict |
| 429 | Verification attempts limited |

### POST /api/auth/mfa/recovery-codes

Replace all recovery codes after reauthentication

Interactive portal session required. Automation tokens and AI keys cannot access MFA settings. No passwords, codes or seeds are written to audit events. Mutations revoke other browser sessions; member reset revokes all target browser sessions. MFA is per-user and opt-in.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Request schema:

```json
{
  "type": "object",
  "properties": {
    "password": {
      "type": "string"
    },
    "code": {
      "type": "string"
    },
    "recovery_code": {
      "type": "string"
    }
  },
  "required": [
    "password"
  ]
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 400 | Invalid or expired enrollment |
| 401 | Password/factor verification failed |
| 403 | Interactive session / role required |
| 409 | MFA state conflict |
| 429 | Verification attempts limited |

### POST /api/auth/mfa/reset

Super Admin: reset another member MFA after own reauthentication

Interactive portal session required. Automation tokens and AI keys cannot access MFA settings. No passwords, codes or seeds are written to audit events. Mutations revoke other browser sessions; member reset revokes all target browser sessions. MFA is per-user and opt-in.

Authentication: portal session or permitted Platform API token; see operation restrictions.

Body: `application/json`.

Request schema:

```json
{
  "type": "object",
  "properties": {
    "password": {
      "type": "string"
    },
    "code": {
      "type": "string"
    },
    "recovery_code": {
      "type": "string"
    },
    "user_id": {
      "type": "string"
    }
  },
  "required": [
    "password"
  ]
}
```

| Status | Meaning |
| --- | --- |
| 200 | Success |
| 400 | Invalid or expired enrollment |
| 401 | Password/factor verification failed |
| 403 | Interactive session / role required |
| 409 | MFA state conflict |
| 429 | Verification attempts limited |

