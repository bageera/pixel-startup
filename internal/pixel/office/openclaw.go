package office

// GO-8 R4: the OpenClaw execution adapter (harnesses/openclaw.py:1-196).
// One chat completion = one task execution, single-turn synchronous; live
// transport injectable; production-without-env stays honest.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// WSOnlyOperations — documented HTTP-only; the WS RPC surface is NOT
// implemented in this adapter (refusal is the honest contract).
var WSOnlyOperations = []string{"session.status", "task.cancel",
	"activity.observe", "native_agent.discover"}

// OpenClawExecution is the execution-side adapter (GO-5's negotiation
// adapter carries only the probe; this one submits work).
type OpenClawExecution struct {
	GatewayURL       string
	Token            string
	Timeout          time.Duration
	ExecutionTimeout time.Duration
	DefaultModel     string
	Transport        InfraTransport // ("GET/POST", url, token, body) -> (status, text)
	results          map[string]map[string]any
}

// OpenClawLiveTransport is the production InfraTransport for the R7 boot
// wiring: one HTTP client, Bearer-when-token, 60s window (python splits
// 2.5s probe / 60s execute; dead hosts fail at TCP connect so the single
// window matches the execution contract).
// ponytail: single 60s window — split per-leg only if a slow unhealthy
// gateway ever shows probe-side latency in evidence.
func OpenClawLiveTransport() InfraTransport {
	client := &http.Client{Timeout: 900 * time.Second}
	return func(method, url, token, body string) (int, string, error) {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, url, reader)
		if err != nil {
			return 0, "", err
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return 0, "", err
		}
		return resp.StatusCode, string(raw), nil
	}
}

func NewOpenClawExecution(gatewayURL, token, defaultModel string, transport InfraTransport) *OpenClawExecution {
	if defaultModel == "" {
		defaultModel = strings.TrimSpace(osGetenv("OPENCLAW_DEFAULT_MODEL"))
	}
	return &OpenClawExecution{GatewayURL: strings.TrimRight(gatewayURL, "/"),
		Token: token, Timeout: 2500 * time.Millisecond,
		ExecutionTimeout: 15 * time.Minute, DefaultModel: defaultModel,
		Transport: transport, results: map[string]map[string]any{}}
}

func osGetenv(k string) string {
	return os.Getenv(k)
}

func (o *OpenClawExecution) Configured() bool { return o.GatewayURL != "" }

// ProbeModels is probe_models (openclaw.py:69-89).
func (o *OpenClawExecution) ProbeModels() map[string]any {
	if o.Transport == nil || o.GatewayURL == "" {
		return map[string]any{"online": false, "error": "unconfigured"}
	}
	status, raw, err := o.Transport("GET", o.GatewayURL+"/v1/models", o.Token, "")
	if err != nil {
		return map[string]any{"online": false, "error": "unreachable"}
	}
	if status == 401 {
		return map[string]any{"online": false, "error": "auth"}
	}
	if status == 404 {
		// "state" quirk retained: this response lacks the state field, so
		// downstream availability reads False — v1 byte-faithful.
		return map[string]any{"auth": "invalid", "model_listing": "unsupported (404)"}
	}
	if status != 200 {
		return map[string]any{"online": false, "error": fmt.Sprintf("gateway HTTP %d", status)}
	}
	var body map[string]any
	_ = jsonUnmarshal(raw, &body)
	models := []any{}
	if data := asAnyList(body["data"]); data != nil {
		for _, m := range data {
			if entry, _ := m.(map[string]any); entry != nil && entry["id"] != nil {
				models = append(models, entry["id"])
			}
		}
	}
	return map[string]any{"online": true, "auth": "ok", "models": models}
}

// Execute is _execute (openclaw.py:91-119).
func (o *OpenClawExecution) Execute(taskID, objective, model string) map[string]any {
	chosen := model
	if chosen == "" {
		chosen = o.DefaultModel
	}
	if chosen == "" {
		probe := o.ProbeModels()
		switch probe["auth"] {
		case "ok":
			if list := asAnyList(probe["models"]); len(list) > 0 {
				chosen = asString(list[0])
			}
		}
	}
	body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":%s}]}`,
		chosen, jsonRender(objective))
	status, raw, err := o.Transport("POST", o.GatewayURL+"/v1/chat/completions", o.Token, body)
	if err != nil {
		return map[string]any{"state": "failed", "error": "gateway unreachable: Transport"}
	}
	switch {
	case status == 401:
		return map[string]any{"state": "failed", "error": "gateway auth rejected"}
	case status != 200:
		return map[string]any{"state": "failed", "error": fmt.Sprintf("gateway HTTP %d", status)}
	}
	var data map[string]any
	if jsonUnmarshal(raw, &data) != nil {
		return map[string]any{"state": "failed", "error": "non-JSON body from gateway"}
	}
	choices := asAnyList(data["choices"])
	if len(choices) == 0 {
		return map[string]any{"state": "failed", "error": "non-JSON body from gateway"}
	}
	choice, _ := choices[0].(map[string]any)
	if choice == nil {
		return map[string]any{"state": "failed", "error": "non-JSON body from gateway"}
	}
	message, _ := choice["message"].(map[string]any)
	output := ""
	if message != nil {
		output = asString(message["content"])
		if output == "" {
			output = asString(message["reasoning_content"])
		}
	}
	_ = o.ExecutionTimeout
	return map[string]any{"state": "completed", "output": output, "model": data["model"]}
}

// Invoke is invoke (openclaw.py:121-196).
func (o *OpenClawExecution) Invoke(operation string, payload map[string]any) map[string]any {
	if payload == nil {
		payload = map[string]any{}
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	switch operation {
	case "gateway.health", "agent.discovery":
		probe := o.ProbeModels()
		if operation == "gateway.health" {
			return map[string]any{"supported": true, "kind": "health", "checked_at": now,
				"result": probe}
		}
		if probe["online"] != true {
			return map[string]any{"supported": true, "kind": "discovery", "checked_at": now,
				"result": map[string]any{"gateway_models": []any{},
					"native_agent_discovery": "unavailable: gateway offline"}}
		}
		return map[string]any{"supported": true, "kind": "discovery", "checked_at": now,
			"result": map[string]any{"gateway_models": probe["models"],
				"native_agent_discovery": "unsupported: model listing is the documented surface at this gateway"}}
	case "task.submit":
		taskID := asString(payload["task_id"])
		objective := asString(payload["objective"])
		if taskID == "" || objective == "" {
			return map[string]any{"supported": false, "operation": operation,
				"reason": "task_id and objective required"}
		}
		probe := o.ProbeModels()
		if probe["online"] != true && probe["auth"] != "ok" {
			return map[string]any{"supported": false, "operation": operation,
				"reason": "gateway offline"}
		}
		model := asString(payload["model"])
		if model == "" {
			model = o.DefaultModel
		}
		if model == "" {
			if list := asAnyList(probe["models"]); len(list) > 0 {
				model = asString(list[0])
			}
		}
		result := o.Execute(taskID, objective, model)
		o.results[taskID] = result
		return map[string]any{"supported": true, "kind": "execution", "checked_at": now,
			"result": map[string]any{"taskId": taskID, "state": result["state"],
				"output": result["output"], "model": result["model"], "error": result["error"]}}
	case "task.result":
		taskID := asString(payload["task_id"])
		stored := o.results[taskID]
		if stored == nil {
			return map[string]any{"supported": false, "operation": operation,
				"reason": "no recorded execution for this task (single-shot sync surface)"}
		}
		return map[string]any{"supported": true, "kind": "execution_result",
			"checked_at": now,
			"result": map[string]any{"taskId": taskID, "state": stored["state"],
				"output": stored["output"], "model": stored["model"]}}
	}
	for _, wsOp := range WSOnlyOperations {
		if operation == wsOp {
			return map[string]any{"supported": false, "operation": operation,
				"reason": "this gateway surface documents only OpenAI-compatible HTTP; " +
					"the WebSocket RPC surface is not implemented in this adapter"}
		}
	}
	return map[string]any{"supported": false, "operation": operation, "reason": "unknown operation"}
}
