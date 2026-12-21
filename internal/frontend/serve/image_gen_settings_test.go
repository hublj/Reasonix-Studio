package serve

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reasonix/internal/contract/config"
	"reasonix/internal/tools/imagegen"
)

func TestImageGenSettingsRoutesKeepKeysOutOfResponses(t *testing.T) {
	srv := newRichProviderServer(t)

	resp, err := http.Get(srv.URL + "/image-gen")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /image-gen = %d", resp.StatusCode)
	}
	var view struct {
		Endpoints []struct {
			ID            string   `json:"id"`
			KeyConfigured bool     `json:"keyConfigured"`
			Models        []string `json:"models"`
		} `json:"endpoints"`
		Presets []struct {
			ID string `json:"id"`
		} `json:"presets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&view); err != nil {
		t.Fatal(err)
	}
	if len(view.Endpoints) != 4 || len(view.Presets) < 4 {
		t.Fatalf("view = %+v", view)
	}

	body := `{"endpoints":[{"id":"sensenova","label":"日日新 SenseNova","protocol":"openai-images","baseUrl":"https://token.sensenova.cn/v1","models":["sensenova-u1.6-lite"]}],"image":{"endpointId":"sensenova","model":"sensenova-u1.6-lite"}}`
	resp2 := postProvider(t, srv.URL, "/image-gen/settings", body)
	if resp2.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp2.Body)
		t.Fatalf("POST /image-gen/settings = %d: %s", resp2.StatusCode, raw)
	}
	resp2.Body.Close()

	resp3 := postProvider(t, srv.URL, "/image-gen/key", `{"id":"sensenova","apiKey":"sk-image-secret"}`)
	raw3, _ := io.ReadAll(resp3.Body)
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("POST /image-gen/key = %d: %s", resp3.StatusCode, raw3)
	}
	if strings.Contains(string(raw3), "sk-image-secret") {
		t.Fatal("response leaked the API key")
	}
	if !config.CredentialStored(imagegen.KeySlot("sensenova")) {
		t.Fatal("key was not stored in the credential store")
	}
	var after struct {
		Endpoints []struct {
			ID            string `json:"id"`
			KeyConfigured bool   `json:"keyConfigured"`
		} `json:"endpoints"`
	}
	if err := json.Unmarshal(raw3, &after); err != nil {
		t.Fatal(err)
	}
	if len(after.Endpoints) != 1 || !after.Endpoints[0].KeyConfigured {
		t.Fatalf("view after key = %+v", after)
	}

	bad := postProvider(t, srv.URL, "/image-gen/settings", `{"endpoints":[{"id":"x","label":"X","protocol":"nope","baseUrl":"https://x.invalid","models":["m"]}],"image":{"endpointId":"","model":""}}`)
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid protocol = %d, want 400", bad.StatusCode)
	}
	bad.Body.Close()
}

func TestImageGenSettingsRefuseWithoutEditGrant(t *testing.T) {
	s := newProviderEditServer(t)
	srv := httptest.NewServer(operatorHandler(s))
	defer srv.Close()
	for _, path := range []string{"/image-gen/settings", "/image-gen/key", "/image-gen/models", "/image-gen/test"} {
		resp := postProvider(t, srv.URL, path, `{}`)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s = %d, want 403 before the host grants editing", path, resp.StatusCode)
		}
		resp.Body.Close()
	}
}
