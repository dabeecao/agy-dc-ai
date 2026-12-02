---
name: agy-dc-ai
description: Configure, monitor, and diagnose the local agy-dc-ai gateway that adds DC AI (dc-ai.dabeecao.org) models to Google Antigravity.
---

# agy-dc-ai Agent Playbook

Use this skill when the user asks to add DC AI models to Antigravity, refresh the DC AI model list, inspect gateway health, check cache hit rate / latency / routing, or troubleshoot `agy-dc-ai`.

## 1. Read-Only Observability (MCP First)
When the `agy-dc-ai-telemetry` MCP server is enabled, prefer:
- `dcai_status` — gateway uptime, endpoint, DC AI models, circuit-breaker health
- `dcai_stats` — request totals, cache hit rate, TTFT/latency, per-model breakdown
- `dcai_billing` — DC AI quota: window used/limit/remaining, daily quota, spendable balance, recent window costs
- `dcai_routes` — tier mappings (`flash`, `flash_lite`, `pro`), background guard, multimodal route, fallback order

## 2. Non-Interactive CLI (`--json`)
- **Connect DC AI** (key from env, never inline): `agy-dc-ai login --api-key-env DC_AI_API_KEY --json`
- **Refresh models** after DC AI adds new ones: `agy-dc-ai models refresh --json`
- **List / toggle models**: `agy-dc-ai models list`, `agy-dc-ai models enable <id>`, `agy-dc-ai models disable <id>`
- **Probe**: `agy-dc-ai test --model <id> --json`, `agy-dc-ai test-tools --model <id> --json`
- **Quota & billing**: `agy-dc-ai usage --json`
- **Diagnostics**: `agy-dc-ai doctor --json`
- **Re-sync Antigravity (App 2.0 / IDE / CLI)**: `agy-dc-ai sync-antigravity`

## 3. UI
- **DC AI Studio** sidecar inside Antigravity (right pane): Models · Account · Usage · Activity · Settings.
