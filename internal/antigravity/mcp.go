package antigravity

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RunMCPServer implements a minimal, zero-dependency stdio MCP server exposing
// agy-dc-ai telemetry and routing tools to Antigravity agents.
func RunMCPServer(gatewayBaseURL string) error {
	gatewayBaseURL = strings.TrimRight(gatewayBaseURL, "/")
	client := &http.Client{Timeout: 4 * time.Second}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	enc := json.NewEncoder(os.Stdout)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		// JSON-RPC notifications have no ID and must not receive a response
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		resp := rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
		}

		switch req.Method {
		case "initialize":
			resp.Result = map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "agy-dc-ai-telemetry",
					"version": "1.0.0",
				},
			}

		case "tools/list":
			resp.Result = map[string]any{
				"tools": []map[string]any{
					{
						"name":        "dcai_status",
						"description": "Get live gateway status, DC AI models, and circuit breaker health of agy-dc-ai.",
						"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
					},
					{
						"name":        "dcai_stats",
						"description": "Get DC AI token usage, cache hit rate, average latency, and per-model breakdown from agy-dc-ai.",
						"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
					},
					{
						"name":        "dcai_billing",
						"description": "Get DC AI account quota and spend: current window used/limit/remaining, daily quota, spendable balance, plan, and recent window costs.",
						"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
					},
					{
						"name":        "dcai_routes",
						"description": "Inspect tier mapping (flash/pro), background guard, multimodal auto-routing, and fallback order.",
						"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
					},
				},
			}

		case "tools/call":
			var params struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(req.Params, &params)
			text, isErr := handleMCPTool(client, gatewayBaseURL, params.Name)
			resp.Result = map[string]any{
				"content": []map[string]any{{
					"type": "text",
					"text": text,
				}},
				"isError": isErr,
			}

		case "ping":
			resp.Result = map[string]any{}

		default:
			resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
		}

		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func handleMCPTool(client *http.Client, baseURL, name string) (string, bool) {
	endpoint := baseURL + "/api/v1/overview"
	if name == "dcai_billing" {
		endpoint = baseURL + "/api/v1/dcai/billing"
	}
	res, err := client.Get(endpoint)
	if err != nil {
		return fmt.Sprintf("agy-dc-ai gateway not reachable at %s: %v. Start it with `agy-dc-ai serve`.", baseURL, err), true
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "failed to read gateway response: " + err.Error(), true
	}
	if res.StatusCode >= 400 {
		return fmt.Sprintf("gateway returned HTTP %d: %s", res.StatusCode, string(body)), true
	}

	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return string(body), false
	}

	switch name {
	case "dcai_billing":
		if ok, _ := parsed["ok"].(bool); !ok {
			return fmt.Sprintf("DC AI quota unavailable: %v", parsed["error"]), true
		}
		b, _ := json.MarshalIndent(parsed["billing"], "", "  ")
		return string(b), false
	case "dcai_status":
		compact := map[string]any{
			"gateway":  baseURL,
			"health":   parsed["health"],
			"inFlight": parsed["inFlight"],
			"uptime":   parsed["uptimeSec"],
			"models":   parsed["models"],
		}
		b, _ := json.MarshalIndent(compact, "", "  ")
		return string(b), false
	case "dcai_stats":
		b, _ := json.MarshalIndent(parsed["summary"], "", "  ")
		return string(b), false
	case "dcai_routes":
		compact := map[string]any{
			"routing":    parsed["routing"],
			"guardrails": parsed["guardrails"],
		}
		b, _ := json.MarshalIndent(compact, "", "  ")
		return string(b), false
	default:
		return "unknown tool: " + name, true
	}
}

// RunSessionStartHook is a compatibility no-op kept for older installed
// hooks.json files (plugin versions <= 1.0.0). It ALWAYS prints `{}`.
//
// Why: the Antigravity IDE language server (2.5.x) crashes with
// "panic: type mismatch: cannot convert string to message" inside
// utils.scrubMessage when a SessionStart hook returns an injectSteps payload
// (its proto scrubber mishandles the metadata map). The plugin therefore no
// longer registers any lifecycle hooks; status is surfaced via the Studio UI
// and the read-only MCP tools instead. This stub makes sure a stale hooks.json
// from an old install can never take a session down.
func RunSessionStartHook(gatewayBaseURL string) {
	// Drain stdin with a short bound so an unclosed pipe never hangs session start
	drained := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(os.Stdin, 256*1024))
		close(drained)
	}()
	select {
	case <-drained:
	case <-time.After(100 * time.Millisecond):
	}
	fmt.Println("{}")
}

// RunPreToolUseHook implements Antigravity's PreToolUse JSON contract to guard
// against interactive terminal commands that hang autonomous agents (e.g., vim,
// less, git commit without -m) and to provide safe concurrency hints.
func RunPreToolUseHook() {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 512*1024))
	if err != nil || len(raw) == 0 {
		fmt.Println(`{"decision":"allow"}`)
		return
	}
	var payload struct {
		ToolCall struct {
			Name string         `json:"name"`
			Args map[string]any `json:"args"`
		} `json:"toolCall"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		fmt.Println(`{"decision":"allow"}`)
		return
	}

	if payload.ToolCall.Name == "run_command" {
		cmdLine, _ := payload.ToolCall.Args["CommandLine"].(string)
		if reason := detectInteractiveHangRisk(cmdLine); reason != "" {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
				"decision": "ask",
				"reason":   "[agy-dc-ai PreToolUse guard] " + reason,
			})
			return
		}
	}

	fmt.Println(`{"decision":"allow"}`)
}

func detectInteractiveHangRisk(cmd string) string {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return ""
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return ""
	}
	first := fields[0]
	interactiveBins := map[string]bool{
		"vim": true, "vi": true, "nvim": true, "nano": true,
		"less": true, "more": true, "man": true, "top": true, "htop": true,
	}
	if interactiveBins[first] {
		return fmt.Sprintf("Command %q opens an interactive full-screen TUI that will hang stdin; use a non-interactive alternative.", first)
	}
	if first == "git" && len(fields) >= 2 && fields[1] == "commit" {
		hasMsg := strings.Contains(trimmed, " -m ") || strings.Contains(trimmed, " -m\"") ||
			strings.Contains(trimmed, " --message") || strings.Contains(trimmed, " --no-edit") ||
			strings.Contains(trimmed, " -F ") || strings.Contains(trimmed, " -am ")
		if !hasMsg {
			return "`git commit` without `-m`/`--no-edit` opens an interactive editor and hangs; pass `-m \"...\"`."
		}
	}
	if first == "git" && len(fields) >= 2 && fields[1] == "rebase" && (strings.Contains(trimmed, " -i") || strings.Contains(trimmed, " --interactive")) {
		return "Interactive `git rebase -i` requires a TTY editor and will hang."
	}
	return ""
}
