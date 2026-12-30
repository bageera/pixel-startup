package pixel

// GO-AI route family: /api/ai/status and /api/ai/chat. Uses the LiteLLM
// surface behind the OpenClaw gateway (LITELLM_URL/LITELLM_TOKEN/LITELLM_MODEL).

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"app/internal/pixel/office"
	"app/internal/pixel/orgstore"

	web "go.laravel.com/web"
)

func envString(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func litellmURL() string   { return strings.TrimRight(os.Getenv("LITELLM_URL"), "/") }
func litellmToken() string { return os.Getenv("LITELLM_TOKEN") }
func litellmModel() string { return envString("LITELLM_MODEL", "glm-5.3-flash") }

// AIStatus checks whether the configured LiteLLM endpoint is reachable.
// It always returns HTTP 200; unavailable is expressed in the JSON body.
func AIStatus(_ *web.Request) *web.Response {
	url := litellmURL()
	token := litellmToken()
	model := litellmModel()

	if url == "" || token == "" {
		return web.JSON(map[string]any{
			"available": false,
			"error":     "LITELLM_URL or LITELLM_TOKEN not configured",
		}).WithStatus(200)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest("GET", url+"/v1/models", nil)
	if err != nil {
		return web.JSON(map[string]any{"available": false, "error": err.Error()}).WithStatus(200)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return web.JSON(map[string]any{"available": false, "error": err.Error()}).WithStatus(200)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return web.JSON(map[string]any{
			"available": false,
			"error":     fmt.Sprintf("LiteLLM returned %d", resp.StatusCode),
		}).WithStatus(200)
	}

	var data struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	models := []string{}
	if err := json.Unmarshal(body, &data); err == nil {
		for _, m := range data.Data {
			if m.ID != "" {
				models = append(models, m.ID)
			}
		}
	}

	return web.JSON(map[string]any{
		"available": true,
		"url":       url,
		"model":     model,
		"models":    models,
	}).WithStatus(200)
}

// AIChat performs a single-turn chat completion against LiteLLM.
func AIChat(r *web.Request) *web.Response {
	if !requireAuth(r) {
		return unauth()
	}

	var body struct {
		Prompt string `json:"prompt"`
		Mode   string `json:"mode"`
	}
	_ = r.JSONInto(&body)
	if strings.TrimSpace(body.Prompt) == "" {
		return web.JSON(map[string]any{"error": "prompt is required"}).WithStatus(422)
	}

	mode := body.Mode
	if mode == "" {
		mode = "nav"
	}

	url := litellmURL()
	token := litellmToken()
	model := litellmModel()
	if url == "" || token == "" {
		return web.JSON(map[string]any{"error": "LiteLLM is not configured"}).WithStatus(503)
	}

	systemPrompt := buildSystemPrompt(mode)

	provider := &office.InfraProvider{
		BaseURL: url,
		Token:   token,
		Model:   model,
	}

	payload := map[string]any{
		"messages": []any{
			map[string]any{"role": "system", "content": systemPrompt},
			map[string]any{"role": "user", "content": body.Prompt},
		},
	}
	out := provider.Chat(payload)
	if errVal, ok := out["error"]; ok && errVal != nil {
		return web.JSON(map[string]any{
			"error": fmt.Sprintf("LiteLLM API error: %v", errVal),
		}).WithStatus(502)
	}

	response := map[string]any{
		"response": asString(out["content"]),
		"model":    asString(out["model"]),
	}
	if mode == "chief" {
		response["mode"] = "chief"
		response["harness"] = "openclaw"
	}
	return web.JSON(response)
}

func buildSystemPrompt(mode string) string {
	d := orgDB()
	employees := []map[string]any{}
	if d != nil {
		if rows, err := orgstore.NewEmployeeStore(d).All(); err == nil {
			employees = rows
		}
	}

	if mode == "chief" {
		var b strings.Builder
		b.WriteString("You are the Chief of Staff for Pixel Office. Ground yourself in the current operational reality:\n")
		b.WriteString("\nRoster:\n")
		for _, e := range employees {
			fmt.Fprintf(&b, "- %s (%s) [%s]\n",
				asString(e["display_name"]), asString(e["employee_id"]), asString(e["lifecycle"]))
		}
		if d != nil {
			if rows, err := d.Query("SELECT task_id, kind, status, objective FROM tasks" +
				" WHERE status IN ('created','authorized','planning','dispatched','running','blocked')" +
				" ORDER BY updated_at DESC LIMIT 25"); err == nil {
				b.WriteString("\nTask board:\n")
				for _, t := range rows {
					fmt.Fprintf(&b, "- %s %s (%s): %s\n",
						asString(t["task_id"]), asString(t["kind"]), asString(t["status"]), asString(t["objective"]))
				}
			}
			if rows, err := d.Query("SELECT COUNT(*) AS n FROM approvals WHERE status = 'pending'"); err == nil && len(rows) > 0 {
				b.WriteString(fmt.Sprintf("\nPending approvals: %v\n", asInt64(rows[0]["n"])))
			}
		}
		b.WriteString("\nAnswer as a concise executive briefing.\n")
		return b.String()
	}

	// nav mode default
	var b strings.Builder
	b.WriteString("You are a navigation assistant for Pixel Office. Help the user move around the available systems.\n")
	if len(employees) > 0 {
		b.WriteString("\nAvailable employees:\n")
		for _, e := range employees {
			fmt.Fprintf(&b, "- %s (%s, %s)\n",
				asString(e["display_name"]), asString(e["employee_id"]), asString(e["harness"]))
		}
	}
	b.WriteString("\nRespond briefly and actionably.\n")
	return b.String()
}
