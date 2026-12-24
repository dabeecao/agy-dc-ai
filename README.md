# agy-dc-ai

Use **[DC AI Gateway](https://dc-ai.dabeecao.org)** models (`https://dc-ai.dabeecao.org/v1`) directly inside the official **Google Antigravity** App 2.0, IDE, and CLI.

`agy-dc-ai` is a local loopback gateway plus an Antigravity sidecar plugin (**DC AI Studio**). Paste your DC AI API key once; every DC AI chat model shows up in the Antigravity model picker next to native Gemini/Claude models, in the Orchestrator and Executor slots, and inside `/swarm`. Nothing in the Antigravity binary is patched, and all traffic between Antigravity and the gateway stays on `127.0.0.1:24190`.

## Features

- **One key, all models.** Fetches `/v1/models` (or `/v1beta/models` on Gemini wire) from DC AI, filters out embeddings/TTS/image models, reads vision, tool-calling, thinking support, and token limits directly from DC AI's gateway metadata, and syncs the rest into Antigravity. `Refresh` keeps your on/off choices.
- **Four wire protocols — switch anytime.** Pick `openai-responses` (default), `openai-completions`, `anthropic-messages`, or `google-generative-ai` in **Studio → Account** (or `agy-dc-ai models endpoint …`):

  | Protocol | Client endpoint | Auth header | Thinking control |
  | --- | --- | --- | --- |
  | `openai-responses` (default) | `/v1/responses` | `authorization: Bearer` | `reasoning.effort` |
  | `openai-completions` | `/v1/chat/completions` | `authorization: Bearer` | `reasoning_effort` + `thinking` |
  | `anthropic-messages` | `/v1/messages` | `x-api-key` + `anthropic-version` | `thinking` budget or `output_config.effort` |
  | `google-generative-ai` | `/v1beta/models/<id>:streamGenerateContent` | `x-goog-api-key` | `thinkingConfig.thinkingLevel` |

  All four protocols preserve each model's full vendor reasoning ladder (including `xhigh` on Gemini Helium, Neon and Hydrogen via `thinkingConfig.thinkingLevel`).
- **Per-family reasoning ladders.** Each model gets the vendor-documented thinking ladder and wire shape:

  | Family | Levels | Wire shape on DC AI |
  | --- | --- | --- |
  | DeepSeek | `none` / `low` / `high` / `max` | `thinking: {type: "enabled"/"disabled"}` + `reasoning_effort` |
  | OpenAI (GPT, o-series) | `low` / `medium` / `high` / `xhigh` / `max` | `reasoning.effort` / `reasoning_effort` |
  | Google Gemini | per model (`minimal` on Flash/Flash-Lite, `xhigh` on Helium/Neon/Hydrogen, `low`/`high` on `gemini-3-pro-preview`) | `thinkingConfig.thinkingLevel` or OpenAI/Anthropic effort |
  | Anthropic Claude | `low` / `medium` / `high` / `xhigh` / `max` (`xhigh` on 4.7 / 5 / 5.5+; 4.6 stops at `max`) | 4.6+: `thinking: {type: "adaptive"}` + `output_config.effort`; 4.0–4.5: manual `budget_tokens` |
  | xAI Grok | `low` / `medium` / `high` / `xhigh` (`xhigh` on 4.6+; 4.5 stops at `high`) | `reasoning_effort` / `reasoning.effort` |
  | Zhipu GLM | `low` / `high` / `max` | `thinking` + `reasoning_effort` |
  | Qwen & other reasoning models | single thinking toggle | `thinking` / `reasoning_effort` |

  `none` ("off") is only exposed where the vendor documents disabling thinking (`deepseek`, `qwen`/`other`).
- **Every thinking level in the picker.** Each model's full vendor ladder is exposed, with the model's default effort pre-selected.
- **Antigravity-native translation.** Gemini wire ⇄ OpenAI Responses / Chat Completions / Anthropic Messages / Google Gemini with streaming, tool calls, images, `reasoning_content` / thinking blocks streamed as thoughts and replayed on tool-call turns, and cache-hit telemetry.
- **What you pick is what runs.** No smart routing or cross-model fallback: every request goes to exactly the model selected in Antigravity (transient 429/5xx are retried on that same model).
- **Vision for text-only models.** When a model without image input (e.g. DeepSeek) receives an image/video, the request routes to a vision model instead (on by default; toggle and choose the model in **Studio → Settings → Vision**).
- **Quota & billing dashboard.** Current window used/limit/remaining with reset countdown, daily quota and usage rate, spendable balance, plan/limits, and the recent window cost table — read from the DC AI gateway (`/v1/dashboard/billing/subscription`, `/v1/usage`, with fallbacks). Missing values show as `—`, never a made-up zero. Available in the Studio **Usage** tab, `agy-dc-ai usage`, and the `dcai_billing` MCP tool.
- **DC AI Studio** sidecar (Models · Account · Usage · Activity · Settings) themed from Antigravity's own tokens, plus read-only MCP tools (`dcai_status`, `dcai_stats`, `dcai_billing`).
- **Safe by default.** Loopback-only admin API (DNS-rebinding/CSRF guards), URL/SSRF validation on gateway URLs (HTTPS required for public hosts, private/loopback opt-in, no embedded credentials), API key stored in a `0600` vault and masked everywhere, prompts never logged, `.agy-dc-ai.bak` backups and a clean `uninstall`.

## Install

### Quick install (pre-built binary, no Go required)

Downloads the latest release binary from GitHub Releases, verifies its `SHA256SUMS.txt` checksum, sets up the background service, and extracts the embedded DC AI Studio plugin:

**macOS / Linux**

```bash
curl -fsSL https://raw.githubusercontent.com/dabeecao/agy-dc-ai/main/install.sh | bash
```

**Windows (PowerShell)**

```powershell
irm https://raw.githubusercontent.com/dabeecao/agy-dc-ai/main/install.ps1 | iex
```

### Build from source (Go 1.26+)

**macOS / Linux**

```bash
git clone https://github.com/dabeecao/agy-dc-ai.git && cd agy-dc-ai
./install.sh            # or: make setup (pass --release to download pre-built)
```

**Windows (PowerShell)**

```powershell
git clone https://github.com/dabeecao/agy-dc-ai.git; cd agy-dc-ai
.\install.ps1           # pass -Release to download pre-built
```

The installer places the binary in `~/.local/bin` (Windows: `%LOCALAPPDATA%\agy-dc-ai\bin`), registers the background service (`systemd --user` / `LaunchAgent` / Startup launcher), installs the DC AI Studio plugin, and syncs Antigravity.

### Update

```bash
agy-dc-ai update --check    # check if a newer release is available
agy-dc-ai update            # download, verify SHA-256, replace binary, restart service & refresh plugin
```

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
agy-dc-ai models endpoint openai-responses   # or: openai-completions, anthropic-messages, google-generative-ai
agy-dc-ai test --model claude-sonnet-4-6
agy-dc-ai test-tools --model deepseek-v4-flash
agy-dc-ai doctor
```

Pick a model in Antigravity, or run it from the CLI:

```bash
agy-dc-ai agy --model claude-sonnet-4-6 --effort max
```

To pick a DC AI model interactively, start `agy-dc-ai agy` and enter `/model`. Starting plain `agy` in its default Google sign-in mode may not show those models even after sync. The wrapper also accepts the namespaced ID (`dcai/claude-sonnet-4-6`) and routes only that session through the local gateway.

### Antigravity compatibility

Tested on macOS Apple Silicon with Antigravity CLI 1.6.4. The CLI streamed responses through all four protocols against a local mock provider, and discovered the three MCP tools. For App 2.43.1, verification covered the launch hook and simulated model catalog. The live desktop picker and standalone IDE still need manual verification.

`agy-dc-ai sync-antigravity` writes the CLI custom models as an object keyed by ID and migrates the legacy array without changing your global sign-in provider. If `agy` already quarantined the old file, re-run sync with the updated binary to repopulate the gateway models. Antigravity Desktop uses a separate integration and can be started normally.

When DC AI lists [Gemini Helium](https://antigravity.google/docs/models/) as `gemini-helium` or `gemini-4-helium`, both IDs support `low`, `medium`, `high` (default) and `xhigh` unless the gateway specifies different capabilities. Use the ID shown by `agy-dc-ai models list`. On [CLI 1.6+](https://antigravity.google/docs/cli/reference/), `--no-server` keeps a session independent of any running shared CLI server.

```bash
agy-dc-ai agy --no-server --model gemini-helium --effort xhigh
```

After upgrading from v0.2.4 or earlier, run `agy-dc-ai models refresh` once to update cached capabilities while preserving enabled models and aliases. Restart Antigravity to reload the plugin. The plugin now registers its MCP server as `telemetry`. Update any rules that reference the previous server key `agy-dc-ai-telemetry`. The three tool names are unchanged.

## CLI

| Command | Purpose |
|---|---|
| `agy-dc-ai login [--api-key-env VAR] [--base-url URL] [--api openai-responses\|openai-completions\|anthropic-messages\|google-generative-ai] [--enable-all] [--sync] [--json]` | Save the DC AI key, fetch models, sync Antigravity |
| `agy-dc-ai models [list\|refresh\|enable\|disable] [ids…\|all]` | Manage DC AI models |
| `agy-dc-ai models endpoint <openai-responses\|openai-completions\|anthropic-messages\|google-generative-ai>` | Choose the DC AI wire protocol for all models |
| `agy-dc-ai usage [--json]` | DC AI quota, daily usage, balance and recent window costs |
| `agy-dc-ai test` / `test-tools [--model id]` | Probe chat / tool calling through the gateway |
| `agy-dc-ai serve [--port 24190]` | Run the loopback gateway |
| `agy-dc-ai sync-antigravity [--remove] [--unlock-orchestrator]` | Apply/remove Antigravity integration |
| `agy-dc-ai agy [--model alias] [args…]` | Launch an isolated `agy` CLI session through the gateway |
| `agy-dc-ai status` / `doctor [--json]` | Live status and diagnostics (keys masked) |
| `agy-dc-ai install [--sync]` / `repair` / `uninstall` | Background service and integrations |
| `agy-dc-ai install-plugin` | Install/update the DC AI Studio plugin |
| `agy-dc-ai update [--check] [--version vX.Y.Z] [--force] [--json]` | Check or install the latest release binary (with SHA-256 verification) |
| `agy-dc-ai mcp` | Read-only stdio MCP server |

## Repair and uninstall

Quit Antigravity before maintenance and reopen it afterwards. Studio → Settings → Maintenance provides commands to copy into a terminal, even when the gateway is offline.

- `agy-dc-ai repair` restores the bundled plugin, syncs Desktop, CLI and IDE settings, reinstalls the service and checks gateway health. It does not reset your API key or model choices.
- `agy-dc-ai uninstall` removes the service, integrations and plugin but retains the binary, vault, logs and backups for recovery. `--keep-settings` skips settings and hook cleanup.
- `agy-dc-ai uninstall --purge --yes` also permanently removes the standard vault (including API keys and metrics), managed backups, macOS gateway log and the running CLI at its standard installation path. Custom locations and running Windows binaries may need manual cleanup. Do not combine with `--keep-settings`.

## Unlock Orchestrator/Executor on free tiers

Opt-in: **DC AI Studio → Settings → Unlock Orchestrator mode** or `agy-dc-ai sync-antigravity --unlock-orchestrator`. This injects Antigravity's tier-gated `gemini-pro-orchestrator` picker entry, backed by your first DC AI model, and makes DC AI models the default Orchestrator/Executor. Client-side catalog injection only — no Google OAuth tokens are read.

## Architecture

```mermaid
flowchart LR
    A["Antigravity App 2.0 / IDE / CLI"] -->|"Gemini wire"| B["agy-dc-ai (127.0.0.1:24190)"]
    A -->|"CloudCode / AICode"| C["Catalog + Orchestrator/Executor roles injection"]
    B --> D["Guardrails + Router"]
    D --> E["Protocol translator\n(Responses / Chat / Anthropic / Gemini)"]
    E -->|"HTTPS"| F["DC AI Gateway  dc-ai.dabeecao.org"]
    C -.->|"OAuth passthrough"| G["Native Google models"]
    B --> H["DC AI Studio + MCP"]
```

Details: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) · [docs/CROSS_PLATFORM.md](docs/CROSS_PLATFORM.md).

## Account safety

`agy-dc-ai` never reads, stores, or exports your Google OAuth tokens and never modifies `Antigravity.app`, `app.asar`, or `language_server`. It brings your own DC AI models **into** the official client instead of pulling Google quota out (see Antigravity's [Additional Terms](https://antigravity.google/terms/), §6).

## Development

```bash
make test     # sync embedded plugin + go test -race ./...
node --test internal/plugin/studio.test.mjs  # test the Studio's generated browser script
make build
make cross    # release binaries + SHA256SUMS.txt
```

---

## DC AI Plugins

All official plugins for the **[DC AI Gateway](https://dc-ai.dabeecao.org)** read model capabilities directly from the gateway's `/v1/models` catalog and share the same per-family reasoning ladders, quota & billing dashboard, and URL/SSRF validation defaults:

| Plugin | Client | Wire protocols | Highlights |
| --- | --- | --- | --- |
| **[dsh-dc-ai-api](https://github.com/dabeecao/dsh-dc-ai-api)** | DeepSeek Harness (DSH) | `openai-responses`, `openai-completions`, `anthropic-messages`, `google-generative-ai` | Native provider route, offline catalog snapshot, bilingual settings UI, GitHub update check |
| **[dc-ai-copilot](https://github.com/dabeecao/dc-ai-copilot)** | VS Code Copilot Chat | `openai-completions` *(native Copilot Chat)* | Native Copilot model picker, per-model Vision Proxy, sidebar Control Panel, VS Code SecretStorage |
| **agy-dc-ai** *(this repo)* | Google Antigravity (App 2.0 / IDE / CLI) | `openai-responses`, `openai-completions`, `anthropic-messages`, `google-generative-ai` | Local loopback gateway (`127.0.0.1:24190`), DC AI Studio sidecar, read-only MCP server, Vision auto-route |

---

## License

[MIT](./LICENSE) © 2026 [dabeecao](https://github.com/dabeecao)
