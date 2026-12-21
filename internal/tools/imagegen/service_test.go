package imagegen

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reasonix/internal/base/testenv"
	"strings"
	"testing"
)

var tinyPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}

func testService(t *testing.T, endpoint Endpoint, target Target, key string, secret string) *Service {
	t.Helper()
	settings := Settings{Endpoints: []Endpoint{endpoint}, Image: target}
	return &Service{
		Load:       func() (Settings, error) { return settings, nil },
		Credential: func(slot string) string { return key },
	}
}

func TestGenerateSendsPickedModelAndForwardsExtra(t *testing.T) {
	var seen map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/images/generations" {
			t.Errorf("path = %q", r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&seen)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(tinyPNG)}},
		})
	}))
	defer srv.Close()

	svc := testService(t, Endpoint{ID: "ark", Label: "火山", Protocol: ProtocolOpenAI, BaseURL: srv.URL, Models: []string{"m1", "m2"}},
		Target{EndpointID: "ark", Model: "m2"}, "secret-key", "")
	svc.Client = srv.Client()
	work := testenv.TempDir(t)
	results, err := svc.Generate(context.Background(), work, Request{
		Prompt: "a cat", Size: "2K", Count: 1, Filename: "cat",
		Extra: map[string]any{"watermark": false, "seed": float64(42)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer secret-key" {
		t.Fatalf("auth = %q", auth)
	}
	if seen["model"] != "m2" || seen["prompt"] != "a cat" || seen["size"] != "2K" || seen["watermark"] != false {
		t.Fatalf("body = %+v", seen)
	}
	if len(results) != 1 || results[0].RelPath != filepath.ToSlash(filepath.Join("generated-images", "cat.png")) {
		t.Fatalf("results = %+v", results)
	}
	if _, err := os.Stat(results[0].Path); err != nil {
		t.Fatal(err)
	}
}

func TestFetchModelsOpenAISendsKeyAndSorts(t *testing.T) {
	var auth, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "doubao-seedream-4-5"}, {"id": "doubao-seedream-4-0"}, {"id": "doubao-seedream-4-5"}}})
	}))
	defer srv.Close()
	svc := testService(t, Endpoint{ID: "ark", Label: "火山", Protocol: ProtocolOpenAI, BaseURL: srv.URL + "/api/v3", Models: []string{"m"}},
		Target{}, "image-secret", "")
	svc.Client = srv.Client()
	got, err := svc.FetchModels(context.Background(), "ark")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/api/v3/models" || auth != "Bearer image-secret" {
		t.Fatalf("path=%q auth=%q", path, auth)
	}
	if strings.Join(got, ",") != "doubao-seedream-4-0,doubao-seedream-4-5" {
		t.Fatalf("models = %v", got)
	}
}

func TestFetchModelsGeminiStripsPrefixAndFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.URL.Query().Get("key") != "image-secret" {
			t.Errorf("url = %s", r.URL.String())
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{
			{"name": "models/gemini-2.5-flash-image", "supportedGenerationMethods": []string{"generateContent"}},
			{"name": "models/gemini-embedding", "supportedGenerationMethods": []string{"embedContent"}},
		}})
	}))
	defer srv.Close()
	svc := testService(t, Endpoint{ID: "gem", Label: "Gem", Protocol: ProtocolGemini, BaseURL: srv.URL, Models: []string{"m"}},
		Target{}, "image-secret", "")
	svc.Client = srv.Client()
	got, err := svc.FetchModels(context.Background(), "gem")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "gemini-2.5-flash-image" {
		t.Fatalf("models = %v", got)
	}
}

func TestGenerateDownloadsImageURL(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/img.png" {
			_, _ = w.Write(tinyPNG)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"url": srv.URL + "/img.png"}}})
	}))
	defer srv.Close()

	svc := testService(t, Endpoint{ID: "e", Label: "E", Protocol: ProtocolOpenAI, BaseURL: srv.URL, Models: []string{"m"}},
		Target{EndpointID: "e", Model: "m"}, "k", "")
	svc.Client = srv.Client()
	results, err := svc.Generate(context.Background(), testenv.TempDir(t), Request{Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Bytes != len(tinyPNG) || results[0].Size != "1024x1024" {
		t.Fatalf("results = %+v", results)
	}
}

func TestGenerateGeminiInlineData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/models/gemini-2.5-flash-image:generateContent") {
			t.Errorf("path = %q", r.URL.Path)
		}
		var body struct {
			GenerationConfig map[string]any `json:"generationConfig"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.GenerationConfig["imageConfig"] == nil {
			t.Errorf("generationConfig = %+v", body.GenerationConfig)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{"content": map[string]any{
				"parts": []map[string]any{{"inlineData": map[string]any{"data": base64.StdEncoding.EncodeToString(tinyPNG)}}},
			}}},
		})
	}))
	defer srv.Close()
	svc := testService(t, Endpoint{ID: "g", Label: "Gem", Protocol: ProtocolGemini, BaseURL: srv.URL, Models: []string{"gemini-2.5-flash-image"}},
		Target{EndpointID: "g", Model: "gemini-2.5-flash-image"}, "k", "")
	svc.Client = srv.Client()
	results, err := svc.Generate(context.Background(), testenv.TempDir(t), Request{
		Prompt: "x", Extra: map[string]any{"imageConfig": map[string]any{"aspectRatio": "16:9"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Model != "gemini-2.5-flash-image" {
		t.Fatalf("results = %+v", results)
	}
}

func TestGenerateRefusesReservedExtraAndMissingKey(t *testing.T) {
	svc := testService(t, Endpoint{ID: "e", Label: "E", Protocol: ProtocolOpenAI, BaseURL: "http://example.invalid", Models: []string{"m"}},
		Target{EndpointID: "e", Model: "m"}, "k", "")
	if _, err := svc.Generate(context.Background(), testenv.TempDir(t), Request{Prompt: "x", Extra: map[string]any{"model": "other"}}); err == nil {
		t.Fatal("model override in extra was accepted")
	}
	svc.Credential = func(string) string { return "" }
	if _, err := svc.Generate(context.Background(), testenv.TempDir(t), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "No API key") && !strings.Contains(err.Error(), "no API key") {
		t.Fatalf("err = %v", err)
	}
	svc = testService(t, Endpoint{ID: "e", Label: "E", Protocol: ProtocolOpenAI, BaseURL: "http://example.invalid", Models: []string{"m"}},
		Target{}, "k", "")
	if _, err := svc.Generate(context.Background(), testenv.TempDir(t), Request{Prompt: "x"}); err == nil {
		t.Fatal("unconfigured generation was accepted")
	}
}

func TestTestEndpointDoesNotWriteAndUsesStoredKey(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(tinyPNG)}}})
	}))
	defer srv.Close()
	svc := testService(t, Endpoint{ID: "e", Label: "E", Protocol: ProtocolOpenAI, BaseURL: srv.URL, Models: []string{"m"}},
		Target{}, "secret", "")
	svc.Client = srv.Client()
	work := testenv.TempDir(t)
	res, err := svc.TestEndpoint(context.Background(), "e", "")
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer secret" || res.Model != "m" || res.Bytes != len(tinyPNG) {
		t.Fatalf("auth=%q res=%+v", auth, res)
	}
	if _, err := os.Stat(filepath.Join(work, imageDirName)); !os.IsNotExist(err) {
		t.Fatalf("test wrote into workdir: %v", err)
	}
}

func TestSettingsNormalizeAndRoundTrip(t *testing.T) {
	home := testenv.TempDir(t)
	t.Setenv("REASONIX_HOME", home)
	if got := DefaultSettings(); len(got.Endpoints) != 4 {
		t.Fatalf("default endpoints = %+v", got.Endpoints)
	}
	s := NormalizeSettings(Settings{
		Endpoints: []Endpoint{{ID: "My-End", Label: "", Protocol: "", BaseURL: " https://x.test/v1 ", Models: []string{"a", "a", " "}}},
		Image:     Target{EndpointID: "my-end", Model: "missing"},
	})
	if len(s.Endpoints) != 1 || s.Endpoints[0].ID != "my-end" || s.Endpoints[0].Protocol != ProtocolOpenAI || len(s.Endpoints[0].Models) != 1 {
		t.Fatalf("normalized = %+v", s)
	}
	if s.Image != (Target{}) {
		t.Fatalf("stale target kept: %+v", s.Image)
	}
	s.Image = Target{EndpointID: "my-end", Model: "a"}
	if err := SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Image.Model != "a" || len(loaded.Endpoints) != 1 {
		t.Fatalf("loaded = %+v", loaded)
	}
	if KeySlot("my-end") != "IMAGE_GEN_MY_END_API_KEY" {
		t.Fatalf("slot = %q", KeySlot("my-end"))
	}
}
