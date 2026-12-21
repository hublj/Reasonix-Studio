package imagegen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"reasonix/internal/base/netclient"
	"reasonix/internal/contract/config"
	"reasonix/internal/model/visionimage"
	"reasonix/internal/safety/endpointclient"
)

const (
	maxPromptChars = 4000
	maxExtraChars  = 8000
	maxImageBytes  = 40 << 20
	maxReplyBytes  = 48 << 20
	timeout        = 180 * time.Second
	testPrompt     = "Connection test: a small red square centered on a white background."
	imageDirName   = "generated-images"
)

var reservedExtra = map[string]bool{"model": true, "prompt": true, "n": true}

// Request is one image call. Extra carries provider-specific fields the model
// fills in (watermark, seed, aspect ratio, resolution, ...) and is forwarded
// untouched after JSON validation.
type Request struct {
	Prompt   string
	Size     string
	Count    int
	Filename string
	Extra    map[string]any
}

// Result describes one saved image.
type Result struct {
	Path     string
	RelPath  string
	Model    string
	Endpoint string
	Bytes    int
	Size     string
}

// TestResult is what a real minimal image request from settings reports.
type TestResult struct {
	Endpoint  string `json:"endpoint"`
	Model     string `json:"model"`
	Protocol  string `json:"protocol"`
	Bytes     int    `json:"bytes"`
	ElapsedMs int64  `json:"elapsedMs"`
}

// Service talks to the configured image endpoint. Load and Credential are
// fields so tests can inject a fake disk and key store.
type Service struct {
	Client     *http.Client
	Load       func() (Settings, error)
	Credential func(slot string) string
	Now        func() time.Time
}

// NewService builds the production service using Reasonix's proxy settings.
func NewService(proxy netclient.ProxySpec) *Service {
	client, err := endpointclient.New(proxy, netclient.TransportOptions{})
	if err != nil || client == nil {
		client = &http.Client{Timeout: timeout}
	}
	return &Service{
		Client:     client,
		Load:       LoadSettings,
		Credential: config.ReadCredential,
		Now:        time.Now,
	}
}

func (s *Service) load() (Settings, error) {
	if s.Load != nil {
		return s.Load()
	}
	return LoadSettings()
}

func (s *Service) credential(slot string) string {
	if s.Credential != nil {
		return strings.TrimSpace(s.Credential(slot))
	}
	return strings.TrimSpace(config.ReadCredential(slot))
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Target reports the endpoint and model the user picked for the agent, or
// false when image generation is switched off.
func (s *Service) Target() (Endpoint, string, bool) {
	settings, err := s.load()
	if err != nil {
		return Endpoint{}, "", false
	}
	endpoint, model, ok := findTarget(settings)
	return endpoint, model, ok
}

func findTarget(settings Settings) (Endpoint, string, bool) {
	if settings.Image.EndpointID == "" || settings.Image.Model == "" {
		return Endpoint{}, "", false
	}
	for _, e := range settings.Endpoints {
		if e.ID == settings.Image.EndpointID && hasModel(e.Models, settings.Image.Model) {
			return e, settings.Image.Model, true
		}
	}
	return Endpoint{}, "", false
}

func hasModel(models []string, model string) bool {
	for _, m := range models {
		if m == model {
			return true
		}
	}
	return false
}

// Generate draws the requested images with the routed endpoint and saves them
// under workDir/generated-images. The API key never leaves this process.
func (s *Service) Generate(ctx context.Context, workDir string, req Request) ([]Result, error) {
	settings, err := s.load()
	if err != nil {
		return nil, err
	}
	endpoint, model, ok := findTarget(settings)
	if !ok {
		return nil, errors.New("image generation is not configured; pick an endpoint and model in Settings → Image generation")
	}
	if endpoint.BaseURL == "" {
		return nil, fmt.Errorf("image endpoint %q has no base URL", endpoint.Label)
	}
	key := s.credential(KeySlot(endpoint.ID))
	if key == "" {
		return nil, fmt.Errorf("no API key stored for %s; add one in Settings → Image generation", endpoint.Label)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}
	if len([]rune(prompt)) > maxPromptChars {
		return nil, fmt.Errorf("prompt exceeds %d characters", maxPromptChars)
	}
	extra, err := normalizeExtra(req.Extra)
	if err != nil {
		return nil, err
	}
	explicitSize := normalizeSize(req.Size)
	size := explicitSize
	if size == "" {
		if v, ok := extra["size"].(string); ok && strings.TrimSpace(v) != "" {
			size = strings.TrimSpace(v)
		} else {
			size = "1024x1024"
		}
	}
	count := req.Count
	if count == 0 {
		count = 1
	}
	if count < 1 {
		count = 1
	}
	if count > 4 {
		count = 4
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var images [][]byte
	if endpoint.Protocol == ProtocolGemini {
		images, err = s.gemini(ctx, endpoint, model, key, prompt, count, extra)
	} else {
		images, err = s.openAI(ctx, endpoint, model, key, prompt, explicitSize, count, extra)
	}
	if err != nil {
		return nil, err
	}
	return s.write(workDir, endpoint, model, size, req.Filename, images)
}

func (s *Service) write(workDir string, endpoint Endpoint, model, size, filename string, images [][]byte) ([]Result, error) {
	if len(images) == 0 {
		return nil, errors.New("the provider returned no image data")
	}
	dir := workDir
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.MkdirAll(imageDirName, 0o755); err != nil {
		return nil, err
	}
	absDir, err := filepath.Abs(filepath.Join(dir, imageDirName))
	if err != nil {
		return nil, err
	}
	stamp := s.now().Format("20060102-150405")
	out := make([]Result, 0, len(images))
	for i, raw := range images {
		ext := ".png"
		if mime := visionimage.DetectMime(raw); mime != "" {
			if detected := visionimage.Ext(mime); detected != "" {
				ext = detected
			}
		}
		stem := sanitizeStem(filename, stamp, i)
		name := stem + ext
		for suffix := 2; ; suffix++ {
			if _, err := root.Stat(path.Join(imageDirName, name)); errors.Is(err, os.ErrNotExist) {
				break
			}
			name = fmt.Sprintf("%s-%d%s", stem, suffix, ext)
		}
		rel := path.Join(imageDirName, name)
		file, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, err
		}
		if _, err := file.Write(raw); err != nil {
			file.Close()
			return nil, err
		}
		if err := file.Close(); err != nil {
			return nil, err
		}
		out = append(out, Result{
			Path: filepath.Join(absDir, name), RelPath: rel, Model: model,
			Endpoint: endpoint.Label, Bytes: len(raw), Size: size,
		})
	}
	return out, nil
}

// TestEndpoint runs one real minimal request for endpointID without writing a
// file, so settings can say whether endpoint, key, model and request shape work.
func (s *Service) TestEndpoint(ctx context.Context, endpointID, requestedModel string) (TestResult, error) {
	settings, err := s.load()
	if err != nil {
		return TestResult{}, err
	}
	var endpoint Endpoint
	found := false
	for _, e := range settings.Endpoints {
		if e.ID == endpointID {
			endpoint, found = e, true
			break
		}
	}
	if !found {
		return TestResult{}, fmt.Errorf("unknown image endpoint %q", endpointID)
	}
	if endpoint.BaseURL == "" {
		return TestResult{}, fmt.Errorf("image endpoint %q has no base URL", endpoint.Label)
	}
	requested := strings.TrimSpace(requestedModel)
	if requested != "" && !hasModel(endpoint.Models, requested) {
		return TestResult{}, fmt.Errorf("model %q is not listed for %s; add it to Models first", requested, endpoint.Label)
	}
	model := requested
	if model == "" && settings.Image.EndpointID == endpoint.ID && hasModel(endpoint.Models, settings.Image.Model) {
		model = settings.Image.Model
	}
	if model == "" && len(endpoint.Models) > 0 {
		model = endpoint.Models[0]
	}
	if model == "" {
		return TestResult{}, fmt.Errorf("add a model to %s before testing", endpoint.Label)
	}
	key := s.credential(KeySlot(endpoint.ID))
	if key == "" {
		return TestResult{}, fmt.Errorf("no API key stored for %s; save one before testing", endpoint.Label)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	var images [][]byte
	if endpoint.Protocol == ProtocolGemini {
		images, err = s.gemini(ctx, endpoint, model, key, testPrompt, 1, nil)
	} else {
		images, err = s.openAI(ctx, endpoint, model, key, testPrompt, "1024x1024", 1, nil)
	}
	if err != nil {
		return TestResult{}, err
	}
	if len(images) == 0 {
		return TestResult{}, errors.New("the provider returned no image data")
	}
	return TestResult{
		Endpoint: endpoint.Label, Model: model, Protocol: endpoint.Protocol,
		Bytes: len(images[0]), ElapsedMs: time.Since(start).Milliseconds(),
	}, nil
}

// FetchModels lists the provider's models with the stored key. It uses the
// OpenAI-compatible GET /models shape, or Gemini's GET /models?key=... shape.
func (s *Service) FetchModels(ctx context.Context, endpointID string) ([]string, error) {
	settings, err := s.load()
	if err != nil {
		return nil, err
	}
	var endpoint Endpoint
	found := false
	for _, e := range settings.Endpoints {
		if e.ID == endpointID {
			endpoint, found = e, true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("unknown image endpoint %q", endpointID)
	}
	if endpoint.BaseURL == "" {
		return nil, fmt.Errorf("image endpoint %q has no base URL; fill the API address first", endpoint.Label)
	}
	key := s.credential(KeySlot(endpoint.ID))
	if key == "" {
		return nil, fmt.Errorf("no API key stored for %s; save one before fetching models", endpoint.Label)
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	base := strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/")
	var ids []string
	if endpoint.Protocol == ProtocolGemini {
		ids, err = s.fetchGeminiModels(ctx, base, key)
	} else {
		ids, err = s.fetchOpenAIModels(ctx, base, key)
	}
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, errors.New("the provider listed no models; type a model id yourself")
	}
	return out, nil
}

func (s *Service) fetchOpenAIModels(ctx context.Context, base, key string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "reasonix-image-gen/1.0")
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch models failed: %w", redactError(err, key))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read model list: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("model list refused (%d): %s", resp.StatusCode, boundedReply(string(raw), key))
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("model list is not JSON: %s", boundedReply(string(raw), key))
	}
	ids := make([]string, 0, len(payload.Data)+len(payload.Models))
	for _, m := range payload.Data {
		ids = append(ids, m.ID)
	}
	for _, m := range payload.Models {
		if m.ID != "" {
			ids = append(ids, m.ID)
		} else {
			ids = append(ids, strings.TrimPrefix(m.Name, "models/"))
		}
	}
	return ids, nil
}

func (s *Service) fetchGeminiModels(ctx context.Context, base, key string) ([]string, error) {
	endpointURL := base + "/models?key=" + url.QueryEscape(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpointURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "reasonix-image-gen/1.0")
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch models failed: %w", redactError(err, key))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read model list: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("model list refused (%d): %s", resp.StatusCode, boundedReply(string(raw), key))
	}
	var payload struct {
		Models []struct {
			Name                       string   `json:"name"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("model list is not JSON: %s", boundedReply(string(raw), key))
	}
	ids := make([]string, 0, len(payload.Models))
	for _, m := range payload.Models {
		id := strings.TrimPrefix(m.Name, "models/")
		if id == "" {
			continue
		}
		if len(m.SupportedGenerationMethods) > 0 && !slicesContains(m.SupportedGenerationMethods, "generateContent") {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func slicesContains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

type openAIImage struct {
	B64JSON string `json:"b64_json"`
	URL     string `json:"url"`
}

type openAIReply struct {
	Data   []openAIImage `json:"data"`
	Images []openAIImage `json:"images"`
}

func (s *Service) openAI(ctx context.Context, endpoint Endpoint, model, key, prompt, size string, count int, extra map[string]any) ([][]byte, error) {
	base := strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/")
	url := base + "/images/generations"
	body := make(map[string]any, len(extra)+5)
	for k, v := range extra {
		body[k] = v
	}
	body["model"] = model
	body["prompt"] = prompt
	body["n"] = count
	if size != "" {
		body["size"] = size
	} else if _, ok := body["size"]; !ok {
		body["size"] = "1024x1024"
	}
	var payload openAIReply
	if err := s.postJSON(ctx, url, map[string]string{"Authorization": "Bearer " + key}, body, &payload, key); err != nil {
		return nil, err
	}
	entries := payload.Data
	if len(entries) == 0 {
		entries = payload.Images
	}
	if len(entries) == 0 {
		return nil, errors.New("the provider returned no image data")
	}
	if len(entries) > count {
		entries = entries[:count]
	}
	images := make([][]byte, 0, len(entries))
	for _, entry := range entries {
		switch {
		case entry.B64JSON != "":
			raw, err := decodeBase64Image(entry.B64JSON)
			if err != nil {
				return nil, err
			}
			images = append(images, raw)
		case entry.URL != "":
			raw, err := s.download(ctx, entry.URL, key)
			if err != nil {
				return nil, err
			}
			images = append(images, raw)
		default:
			return nil, errors.New("the provider returned neither base64 data nor a URL")
		}
	}
	return images, nil
}

func (s *Service) gemini(ctx context.Context, endpoint Endpoint, model, key, prompt string, count int, extra map[string]any) ([][]byte, error) {
	base := strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/")
	url := fmt.Sprintf("%s/models/%s:generateContent?key=%s", base, escapePath(model), escapeQuery(key))
	images := make([][]byte, 0, count)
	for range count {
		generationConfig := make(map[string]any, len(extra)+1)
		for k, v := range extra {
			generationConfig[k] = v
		}
		generationConfig["responseModalities"] = []string{"TEXT", "IMAGE"}
		body := map[string]any{
			"contents":         []any{map[string]any{"parts": []any{map[string]any{"text": prompt}}}},
			"generationConfig": generationConfig,
		}
		var payload struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						InlineData struct {
							Data string `json:"data"`
						} `json:"inlineData"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := s.postJSON(ctx, url, nil, body, &payload, key); err != nil {
			return nil, err
		}
		encoded := ""
		if len(payload.Candidates) > 0 && len(payload.Candidates[0].Content.Parts) > 0 {
			for _, part := range payload.Candidates[0].Content.Parts {
				if part.InlineData.Data != "" {
					encoded = part.InlineData.Data
					break
				}
			}
		}
		if encoded == "" {
			return nil, errors.New("Gemini returned no image data")
		}
		raw, err := decodeBase64Image(encoded)
		if err != nil {
			return nil, err
		}
		images = append(images, raw)
	}
	return images, nil
}

func (s *Service) postJSON(ctx context.Context, url string, headers map[string]string, body any, into any, secret string) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "reasonix-image-gen/1.0")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return fmt.Errorf("image provider request failed: %w", redactError(err, secret))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes+1))
	if err != nil {
		return fmt.Errorf("read image provider reply: %w", err)
	}
	if int64(len(raw)) > maxReplyBytes {
		return errors.New("image provider reply exceeds 48 MB")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("image provider refused the request (%d): %s", resp.StatusCode, boundedReply(string(raw), secret))
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("image provider returned a non-JSON body: %s", boundedReply(string(raw), secret))
	}
	return nil
}

func (s *Service) download(ctx context.Context, rawURL, secret string) ([]byte, error) {
	if strings.HasPrefix(rawURL, "data:") {
		return decodeBase64Image(rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("image URL is invalid: %w", redactError(err, secret))
	}
	req.Header.Set("User-Agent", "reasonix-image-gen/1.0")
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("image download failed: %w", redactError(err, secret))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("image download failed (%d)", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("image download failed: %w", err)
	}
	if len(raw) > maxImageBytes {
		return nil, errors.New("the provider returned an image larger than 40 MB")
	}
	if len(raw) == 0 {
		return nil, errors.New("the provider returned an empty image")
	}
	return raw, nil
}

func (s *Service) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: timeout}
}

var dataURLPrefix = regexp.MustCompile(`(?i)^data:[^,]*;base64,`)

func decodeBase64Image(value string) ([]byte, error) {
	value = dataURLPrefix.ReplaceAllString(strings.TrimSpace(value), "")
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(value)
	}
	if err != nil {
		return nil, fmt.Errorf("decode image data: %w", err)
	}
	if len(raw) == 0 {
		return nil, errors.New("the provider returned an empty image")
	}
	if len(raw) > maxImageBytes {
		return nil, errors.New("the provider returned an image larger than 40 MB")
	}
	return raw, nil
}

var sizeRE = regexp.MustCompile(`^(\d{2,4})x(\d{2,4})$`)

// normalizeSize keeps literal provider values (auto, 2K, 4K) and WxH shapes,
// and returns "" for anything else so the default applies.
func normalizeSize(value string) string {
	candidate := strings.TrimSpace(value)
	if candidate == "" {
		return ""
	}
	if strings.EqualFold(candidate, "auto") {
		return "auto"
	}
	if strings.EqualFold(candidate, "2k") || strings.EqualFold(candidate, "4k") {
		return strings.ToUpper(candidate)
	}
	if m := sizeRE.FindStringSubmatch(candidate); m != nil {
		var w, h int
		fmt.Sscanf(m[1], "%d", &w)
		fmt.Sscanf(m[2], "%d", &h)
		if w >= 64 && w <= 8192 && h >= 64 && h <= 8192 {
			return fmt.Sprintf("%dx%d", w, h)
		}
	}
	return ""
}

func normalizeExtra(value map[string]any) (map[string]any, error) {
	if value == nil {
		return nil, nil
	}
	for k := range value {
		if reservedExtra[k] {
			return nil, fmt.Errorf("extra.%s is reserved; use the prompt, size and count arguments instead", k)
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("extra must be a JSON object: %w", err)
	}
	if len(encoded) > maxExtraChars {
		return nil, fmt.Errorf("extra is too large (%d characters; max %d)", len(encoded), maxExtraChars)
	}
	return value, nil
}

func sanitizeStem(value, stamp string, index int) string {
	cleaned := strings.TrimSpace(value)
	cleaned = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(cleaned), ".jpeg"), ".jpg"), ".png"), ".webp")
	cleaned = regexp.MustCompile(`[^A-Za-z0-9_-]+`).ReplaceAllString(cleaned, "-")
	cleaned = strings.Trim(cleaned, "-")
	if len(cleaned) > 48 {
		cleaned = cleaned[:48]
	}
	if cleaned == "" {
		cleaned = "image-" + stamp
	}
	if index > 0 {
		return fmt.Sprintf("%s-%d", cleaned, index+1)
	}
	return cleaned
}

func boundedReply(text, secret string) string {
	trimmed := strings.TrimSpace(text)
	trimmed = redactSecret(trimmed, secret)
	trimmed = regexp.MustCompile(`[A-Za-z0-9_-]{32,}`).ReplaceAllString(trimmed, "[redacted]")
	if len(trimmed) > 300 {
		trimmed = trimmed[:300] + "…"
	}
	return trimmed
}

func redactError(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	return errors.New(redactSecret(err.Error(), secret))
}

func redactSecret(text, secret string) string {
	if secret == "" {
		return text
	}
	text = strings.ReplaceAll(text, secret, "[redacted]")
	if escaped := url.QueryEscape(secret); escaped != secret {
		text = strings.ReplaceAll(text, escaped, "[redacted]")
	}
	return text
}

func escapePath(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "/", "%2F"), "?", "%3F")
}

func escapeQuery(s string) string {
	return url.QueryEscape(s)
}
