# agy-dc-ai Agent Guidelines

When the user asks about `agy-dc-ai` gateway health, DC AI model availability, quota/balance, cache hit rate, latency, or routing, prefer the read-only MCP tools `dcai_status`, `dcai_stats`, `dcai_billing`, and `dcai_routes` (or point them to the **DC AI Studio** sidecar panel).

When automating setup or diagnostics via CLI, prefer non-interactive flags (`agy-dc-ai login --api-key-env DC_AI_API_KEY --json`, `agy-dc-ai models refresh --json`, `agy-dc-ai doctor --json`, `agy-dc-ai test-tools --model <id> --json`). Never echo raw API keys in logs or replies.

Do not claim to be a specific model or persona unless explicitly verified from the active session settings.
