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
						"description": "Get live gateway status, in-flight requests, uptime, and DC AI models of agy-dc-ai.",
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
						"description": "Inspect tier mapping (flash/pro), background guard, and multimodal auto-routing.",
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
