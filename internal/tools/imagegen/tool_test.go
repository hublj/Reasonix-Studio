package imagegen

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reasonix/internal/base/testenv"
)

func TestToolSchemaAndResultNeverExposeKeyOrAllowModelSwitch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "picked-model" {
			t.Errorf("model sent = %v, want picked-model", body["model"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(tinyPNG)}}})
	}))
	defer srv.Close()

	svc := testService(t, Endpoint{ID: "e", Label: "测试接口", Protocol: ProtocolOpenAI, BaseURL: srv.URL, Models: []string{"picked-model", "other-model"}},
		Target{EndpointID: "e", Model: "picked-model"}, "sk-tool-secret", "")
	svc.Client = srv.Client()
	tool := NewTool(testenv.TempDir(t), svc)

	if strings.Contains(tool.Description(), "sk-tool-secret") {
		t.Fatal("tool description leaked the key")
	}
	schema := string(tool.Schema())
	if !strings.Contains(schema, `"prompt"`) || !strings.Contains(schema, `"extra"`) || strings.Contains(schema, "picked-model") {
		t.Fatalf("schema = %s", schema)
	}
	if strings.Contains(schema, "model") && strings.Contains(schema, `"model":`) {
		t.Fatalf("schema exposes a model switch: %s", schema)
	}

	out, err := tool.Execute(context.Background(), json.RawMessage(`{"prompt":"a red square","size":"1024x1024","count":1,"extra":{"watermark":false}}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "sk-tool-secret") {
		t.Fatal("tool result leaked the key")
	}
	if !strings.Contains(out, "generated-images/") || !strings.Contains(out, "![generated image](") || !strings.Contains(out, "picked-model") {
		t.Fatalf("tool result = %s", out)
	}
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"prompt":"x","extra":{"model":"other-model"}}`)); err == nil {
		t.Fatal("tool accepted a model override in extra")
	}
}
