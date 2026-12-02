<p align="right">
  <strong>English</strong> · <a href="README.vi.md">Tiếng Việt</a>
</p>

# agy-dc-ai

Use **[DC AI](https://dc-ai.dabeecao.org)** models (`https://dc-ai.dabeecao.org/v1`) directly inside the official **Google Antigravity** App 2.0, IDE, and CLI.

`agy-dc-ai` is a local loopback gateway plus an Antigravity sidecar plugin (**DC AI Studio**). Paste your DC AI API key once; every DC AI chat model shows up in the Antigravity model picker next to native Gemini/Claude models, in the Orchestrator and Executor slots, and inside `/swarm`. Nothing in the Antigravity binary is patched, and all traffic between Antigravity and the gateway stays on `127.0.0.1:24190`.

> Built on the architecture of [minhdevtry/agy-byom](https://github.com/minhdevtry/agy-byom) (MIT), trimmed down to DC AI only. Model capability detection follows [dabeecao/dc-ai-copilot](https://github.com/dabeecao/dc-ai-copilot).

## Features

- **One key, all models.** Fetches `GET /v1/models` from DC AI, filters out embeddings/TTS/image models, and syncs the rest into Antigravity. `Refresh` keeps your on/off choices.
- **Per-family reasoning that DC AI accepts.** Each model gets a vendor-documented effort ladder (shown as thinking levels in the picker) and the right wire shape:
  | Family | Request fields sent to DC AI |
  |---|---|
  | Claude 4.6+ / 5 (adaptive) | `thinking: {type: "adaptive"}` + `output_config.effort` |
  | Claude 4.0–4.5 (manual) | `thinking: {type: "enabled", budget_tokens}` |
  | Mistral reasoning | `reasoning_effort` |
  | DeepSeek, GPT, Gemini, Grok, GLM, others | `thinking: {type: "enabled"/"disabled"}` + `reasoning_effort` |
  On `/v1/responses` the effort is sent as `reasoning.effort` (Claude adds the same `thinking`/`output_config`). Efforts are clamped to what the model supports; "off" is only sent to models that can actually disable thinking. Capability detection uses DC AI's `/v1/models` metadata (`supports_thinking`, `supports_tools`, `max_output_tokens`, `modalities`, `supported_endpoints`) and dc-ai-copilot's per-family tables.
- **Chat Completions or Responses — your choice.** Pick the default DC AI endpoint (`/v1/chat/completions` or `/v1/responses`) in **Studio → Account**, and override it per model from the Models tab (or `agy-dc-ai models endpoint …`).
- **Every thinking level in the picker.** Each model's full ladder from dc-ai-copilot is exposed, including `None` for models that can disable thinking and `Max` (e.g. DeepSeek: None · Low · High · Max). The model's default effort is pre-selected.
- **Antigravity-native translation.** Gemini wire ⇄ OpenAI Chat Completions / Responses with streaming, tool calls, images, `reasoning_content` streamed as thoughts and replayed on tool-call turns, cache-hit telemetry.
- **Vision awareness & smart routing.** Text-only models (e.g. DeepSeek) can auto-reroute image requests to a vision model; background utility calls (titles, `/compact`) go to a fast model at low effort; automatic fallback on 429/5xx with circuit breakers.
- **Quota & billing like dc-ai-copilot.** Current window used/limit/remaining with reset countdown, daily quota and usage rate, spendable balance, plan/limits, and the recent window cost table — read from the DC AI gateway (`/v1/dashboard/billing/subscription`, `/v1/usage`, with fallbacks). Missing values show as "—", never a made-up zero. Available in the Studio **Usage** tab, `agy-dc-ai usage`, and the `dcai_billing` MCP tool.
- **DC AI Studio** sidecar (Models · Account · Usage · Activity · Settings) themed from Antigravity's own tokens, plus read-only MCP tools (`dcai_status`, `dcai_stats`, `dcai_billing`, `dcai_routes`).
- **Safe by default.** Loopback-only admin API (DNS-rebinding/CSRF guards), API key stored in a `0600` vault and masked everywhere, prompts never logged, `.agy-dc-ai.bak` backups and a clean `uninstall`.

## Install (build from source, Go 1.26+)

**macOS / Linux**

```bash
git clone https://github.com/dabeecao/agy-dc-ai.git && cd agy-dc-ai
./install.sh            # or: make setup
```

**Windows (PowerShell)**

```powershell
git clone https://github.com/dabeecao/agy-dc-ai.git; cd agy-dc-ai
.\install.ps1
```

The installer builds the binary to `~/.local/bin` (Windows: `%LOCALAPPDATA%\agy-dc-ai\bin`), registers the background service (`systemd --user` / `LaunchAgent` / Startup launcher), installs the DC AI Studio plugin, and syncs Antigravity.

## Connect DC AI

**In Antigravity:** open **DC AI Studio** (right pane) → **Account** → paste your API key → **Save key & load models**. Restart Antigravity once if the panel says settings changed.

**From a terminal:**

```bash
export DC_AI_API_KEY=sk-...
agy-dc-ai login                 # saves key, fetches models, syncs Antigravity
agy-dc-ai models list           # see Antigravity IDs, inputs, reasoning ladders
agy-dc-ai models refresh        # pick up new DC AI models later
agy-dc-ai models disable gemini-3.6-flash
agy-dc-ai usage                 # quota, balance, recent window costs
agy-dc-ai models endpoint responses             # default endpoint → /v1/responses
agy-dc-ai models endpoint chat deepseek-v4.1-flash  # per-model override
agy-dc-ai test --model claude-sonnet-4-6
agy-dc-ai test-tools --model deepseek-v4-flash
agy-dc-ai doctor
```

Pick a model in Antigravity, or call it explicitly with an effort suffix, e.g. `dcai/claude-sonnet-4-6@max` via the `agy` CLI (`agy-dc-ai agy --model claude-sonnet-4-6`).

## CLI

| Command | Purpose |
|---|---|
| `agy-dc-ai login [--api-key-env VAR] [--base-url URL] [--api chat\|responses] [--enable-all] [--sync] [--json]` | Save the DC AI key, fetch models, sync Antigravity |
| `agy-dc-ai models [list\|refresh\|enable\|disable] [ids…\|all]` | Manage DC AI models |
| `agy-dc-ai models endpoint <chat\|responses\|default> [ids…]` | Default endpoint (no ids) or per-model override |
| `agy-dc-ai usage [--json]` | DC AI quota, daily usage, balance and recent window costs |
| `agy-dc-ai test` / `test-tools [--model id]` | Probe chat / tool calling through the gateway |
| `agy-dc-ai serve [--port 24190]` | Run the loopback gateway |
| `agy-dc-ai sync-antigravity [--remove] [--unlock-orchestrator]` | Apply/remove Antigravity integration |
| `agy-dc-ai agy [--model alias] [args…]` | Launch an isolated `agy` CLI session through the gateway |
| `agy-dc-ai status` / `doctor [--json]` | Live status and diagnostics (keys masked) |
| `agy-dc-ai install [--sync]` / `uninstall [--purge]` | Background service and integrations |
| `agy-dc-ai install-plugin` | Install/update the DC AI Studio plugin |
| `agy-dc-ai mcp` | Read-only stdio MCP server |

## Unlock Orchestrator/Executor on free tiers

Opt-in: **DC AI Studio → Settings → Unlock Orchestrator mode** or `agy-dc-ai sync-antigravity --unlock-orchestrator`. This injects Antigravity's tier-gated `gemini-pro-orchestrator` picker entry, backed by your first DC AI model, and makes DC AI models the default Orchestrator/Executor. Client-side catalog injection only — no Google OAuth tokens are read.

## Architecture

```mermaid
flowchart LR
    A["Antigravity App 2.0 / IDE / CLI"] -->|"Gemini wire"| B["agy-dc-ai (127.0.0.1:24190)"]
    A -->|"CloudCode / AICode"| C["Catalog + Orchestrator/Executor roles injection"]
    B --> D["Guardrails + Smart router"]
    D --> E["Gemini → OpenAI Chat translator\n(DC AI reasoning formats)"]
    E -->|"HTTPS"| F["DC AI  dc-ai.dabeecao.org/v1"]
    C -.->|"OAuth passthrough"| G["Native Google models"]
    B --> H["DC AI Studio + MCP"]
```

Details: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) · [docs/CROSS_PLATFORM.md](docs/CROSS_PLATFORM.md).

## Account safety

`agy-dc-ai` never reads, stores, or exports your Google OAuth tokens and never modifies `Antigravity.app`, `app.asar`, or `language_server`. It brings your own DC AI models **into** the official client instead of pulling Google quota out (see Antigravity's [Additional Terms](https://antigravity.google/terms/), §6).

## Development

```bash
make test     # sync embedded plugin + go test -race ./...
make build
make cross    # release binaries + SHA256SUMS.txt
```

## License

[MIT](LICENSE). Includes code derived from [agy-byom](https://github.com/minhdevtry/agy-byom) (MIT, © agy-byom contributors).
