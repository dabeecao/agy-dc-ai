# Architecture & Security Design

## 1. Request Pipeline

### A. Gemini Wire Proxy (`/v1beta/*`, `/v1/*`, `/models/*`)

1. **Ingress (`internal/server/proxy.go`)** — bounded request bodies (32 MB for images). `:countTokens` is estimated locally. A `<model>@<effort>` suffix (emitted by the Antigravity picker's thinking levels) becomes an explicit effort override.
2. **Guardrails (`internal/router/guard.go`)** — sliding 60 s rate limit and concurrency cap.
3. **Router (`internal/router/router.go`)** — direct lookup by `dcai/<alias>`, `provider/model`, alias or id, plus the Orchestrator placeholder when unlocked. The only substitution is the opt-in vision reroute (`vision.autoRoute` / `vision.model`): image/video sent to a text-only model goes to the vision model. An unknown or disabled model returns 404, and each request is served by exactly the model picked in Antigravity (transient 429/5xx are retried on that same model, `guardrails.maxRetries`).
4. **Translation (`internal/protocol/openai.go`)** — Gemini → DC AI `/v1/chat/completions`:
   - JSON Schema normalization (Gemini uppercase types, string-encoded integer keywords), tool-call/tool-result pairing repair after compaction (`sanitizeOpenAIMessages`), images as `image_url` data URLs.
   - Assistant thoughts are replayed as `reasoning_content` on reasoning models (DeepSeek/Kimi/GLM-style thinking models require it on tool-call turns).
   - **Reasoning** (`ResolveEffort` + `applyDCAIReasoning`): effort = explicit override → Gemini `thinkingLevel`/`thinkingBudget` → model default, clamped to the model's ladder (ties round up). Wire shape follows `thinking.format`:

     | `format` | Fields |
     |---|---|
     | `thinking` (default) | `thinking.type` enabled/disabled + `reasoning_effort` |
     | `reasoning_effort` | `reasoning_effort` only (Mistral) |
     | `claude_adaptive` | `thinking.type=adaptive` + `output_config.effort` (no `disabled` for always-on models) |
     | `claude_manual` | `thinking.type=enabled` + `budget_tokens` (< `max_tokens`) |

   - Responses: streamed `reasoning_content`/`reasoning` → Gemini `thought` parts, tool calls emitted in index order with a base64 placeholder `thoughtSignature`, usage incl. `prompt_tokens_details.cached_tokens` / `prompt_cache_hit_tokens`.

### A2. Endpoint & wire protocol selection (`internal/protocol/responses.go`, `anthropic.go`, `google.go`)

The provider's `api` picks one of all four `dsh-dc-ai-api` wire protocols for every model:
- `openai-responses` (default, `/v1/responses` + `Authorization: Bearer`) — emits `instructions`, `input` items (`message`, `function_call`, `function_call_output`, `input_image`), `reasoning.effort` (+ `summary: "auto"`), and Claude `thinking`/`output_config` extras.
- `openai-completions` (legacy alias `openai-compatible`, `/v1/chat/completions` + `Authorization: Bearer`) — classic Chat Completions translation.
- `anthropic-messages` (`/v1/messages` + `x-api-key` + `anthropic-version: 2023-06-01`) — native Anthropic Messages blocks (`text`, `image`, `tool_use`, `tool_result`, `thinking`/`output_config`).
- `google-generative-ai` (`/v1beta/models/<id>:generateContent` / `:streamGenerateContent?alt=sse` + `x-goog-api-key`) — strips synthetic bridge signatures on outbound contents, forwards `thinkingConfig.thinkingLevel`/`thinkingBudget` using the model's full vendor ladder (`MINIMAL`/`LOW`/`MEDIUM`/`HIGH`/`XHIGH`/`MAX`), and preserves native streaming.

Probes (`/api/v1/providers/test*`) use the same selection and report `endpoint` (`responses`, `chat`, `anthropic`, `gemini`).

### B. DC AI catalog (`internal/dcai/catalog.go`)

- `FetchModelsForAPI` → reads `/v1beta/models` (`x-goog-api-key`) for Google or `/v1/models` → `/models` (`x-api-key` or `Authorization: Bearer`) for Anthropic/OpenAI, dropping non-chat ids, non-chat `supported_endpoints`, and image-only `modalities.output` entries.
- `ToModelConfig` reads capabilities directly from DC AI's gateway metadata (`supports_thinking`, `supports_tools`, `context_length`, `max_output_tokens`, `modalities`, `description`) and falls back to vendor ladders (`familyEfforts`, `modelEffortOverrides`, `geminiLevels`) and keyword heuristics.
- `AdaptEffortsForAPI` normalizes vendor ladders uniformly across all four wire protocols without dropping `xhigh`/`max` on `google-generative-ai`. Variant slots use `MODEL_PLACEHOLDER_M334…M1650`.
- `MergeModels` keeps user `enabled`, alias, roles, tags and display name across refreshes; reasoning capabilities are re-inferred each refresh.

### B2. Quota & billing (`internal/dcai/billing.go`, `internal/server/billing.go`)

- Same endpoint contract as dc-ai-copilot: subscription `/v1/dashboard/billing/subscription` → `/dashboard/billing/subscription`; usage `/v1/usage` → `/usage` → `/v1/dashboard/billing/usage` → `/dashboard/billing/usage` (404 falls through to the next path). Paths attach to the gateway root (`/v1` stripped).
- Both endpoints are fetched concurrently; one failing only adds a `warnings` entry. Precedence: usage window wins for spend (`used_usd`, else `total_usage` cents), subscription wins for limits/counters. Window `cost` is in cents. Absent numbers stay `null`.
- `GET /api/v1/dcai/billing` caches for 60 s per base URL + key; `?force=1` / `POST` bypasses it.

### C. CloudCode & AICode interception (`internal/server/cloudcode.go`)

Only three metadata endpoints are augmented so DC AI models appear next to native ones:
- `POST /v1internal:fetchAvailableModels` → `InjectDCAIModelsIntoCatalog` (grouped thinking levels from each model's ladder, padded `maxTokens`)
- `POST /v1internal:listExperiments` and `GET /v1alpha:fetchConfig` → orchestrator/executor role injection

Everything else — including all prompts for native Google models — is passed through with the session's own OAuth headers.

### D. Integration surfaces (`internal/antigravity/`)

| Surface | Mechanism |
|---|---|
| Desktop App 2.0 | Fail-safe shell env hook (`CLOUD_CODE_URL`, `GOOGLE_GEMINI_BASE_URL`, `AICODE_ENDPOINT_URL`) active only while Antigravity resolves its environment and the gateway is healthy |
| CLI (`agy`) | `customModelsConfig.customModels` in `~/.gemini/antigravity-cli/settings.json`, an object keyed by `dcai/<alias>` with `modelName` (the local Gemini model URL) and `label` |
| Antigravity IDE | `jetski.cloudCodeUrl` + `codeiumDev.languageServerEnv` in the IDE user `settings.json` (JSONC-safe, never overwrites a real user key) |

`ApplySync` reports `settingsChanged` only when bytes on disk actually changed, so the Studio shows a restart hint only when needed.

`agy-dc-ai agy` uses a temporary `--settings` file with `modelProvider: "gemini"` and bare gateway model references. The launcher supplies the base URL separately via `GOOGLE_GEMINI_BASE_URL`, so Antigravity does not put an endpoint URL into the model ID. It does not modify the global CLI settings or sign-in provider.

## 2. Plugin (`plugin/`)

- **DC AI Studio sidecar** (`plugin/sidecars/dcai_studio/main.mjs`): Models (toggle/test, effort badges), Account (key, base URL, refresh, probes), Usage (quota & billing, local telemetry), Activity, Settings (vision, guardrails, Antigravity sync, Orchestrator unlock). Proxies to `/api/v1/*` on the gateway.
- **MCP** (`agy-dc-ai mcp`): read-only `dcai_status`, `dcai_stats`, `dcai_billing`.
- No lifecycle hooks (Antigravity IDE LS 2.5.x panics on hook `injectSteps` payloads).

## 3. Admin API

| Route | Purpose |
|---|---|
| `GET /api/v1/overview` | status, models (with efforts), telemetry summary, sync state |
| `GET/PUT /api/v1/config[?sync=1]` | masked config read / validated save (+ optional sync) |
| `POST /api/v1/config/reload` | reload the vault after CLI edits |
| `POST /api/v1/dcai/refresh` | fetch DC AI models, merge, save, optional sync |
| `GET/POST /api/v1/dcai/billing[?force=1]` | DC AI quota & billing (cached 60 s) |
| `POST /api/v1/providers/models` | preview DC AI models without saving |
| `POST /api/v1/providers/test`, `/test-tools` | chat / tool-calling probes |
| `POST /api/v1/antigravity/sync` | apply / remove integration |
| `GET /api/v1/events` | live request SSE |

## 4. Security Model

| Layer | Control |
|---|---|
| Bind | Loopback only; `0.0.0.0` rejected on load and save |
| Admin API | Loopback `Host` check (DNS rebinding), `Sec-Fetch-Site: cross-site` and foreign `Origin` blocked, JSON `Content-Type` on mutations, method enforcement |
| Outbound | Remote upstreams must be `https://`; metadata/link-local hosts blocked; redirects re-validated and stripped of credentials cross-host |
| Secrets | `SecretString` masking everywhere, masked custom headers, `0600` vault in a `0700` dir, atomic writes, symlink rejection |
| Telemetry | Prompts never persisted; upstream error bodies reduced to status codes before writing `metrics.json` |

## 5. Invariants

- Every `thoughtSignature` emitted on the Gemini wire is valid standard base64 (`protocol.PlaceholderThoughtSignature`); no provider data is smuggled through it, so switching between DC AI and native Gemini models never triggers `INVALID_THOUGHT_SIGNATURE`.
- Never send a reasoning level the model's ladder doesn't list, and never send `disabled` to a model that can't turn thinking off — DC AI rejects these (often as a misleading 502).
- Avoid identical consecutive tool-call polling loops; some upstream vendors reject repetitive tool history.
