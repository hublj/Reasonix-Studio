// Package imagegen holds the user's image-generation endpoints and the tool
// that draws with the one endpoint and model the user picked. API keys stay in
// Reasonix's credential store; neither settings nor tool results carry them.
package imagegen

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"reasonix/internal/contract/config"
)

const (
	ProtocolOpenAI = "openai-images"
	ProtocolGemini = "gemini"

	settingsFile = "image-gen.json"
)

// Endpoint is one image provider the user configured. BaseURL is the API root;
// the OpenAI-compatible adapter appends /images/generations.
type Endpoint struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Protocol string   `json:"protocol"`
	BaseURL  string   `json:"baseUrl"`
	Models   []string `json:"models"`
}

// Target is the endpoint and model the agent is allowed to use. Empty IDs mean
// image generation is off.
type Target struct {
	EndpointID string `json:"endpointId"`
	Model      string `json:"model"`
}

// Settings is the persisted image-generation configuration without secrets.
type Settings struct {
	Endpoints []Endpoint `json:"endpoints"`
	Image     Target     `json:"image"`
}

// Preset is a starting point offered in settings; adding one copies its fields
// into an Endpoint.
type Preset struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Protocol string   `json:"protocol"`
	BaseURL  string   `json:"baseUrl"`
	Models   []string `json:"models"`
	DocsURL  string   `json:"docsUrl,omitempty"`
}

// Presets mirrors the local pi-rig media presets. A brand preset is a shortcut;
// custom templates start empty so any compatible endpoint can be added.
var Presets = []Preset{
	{
		ID: "sensenova", Label: "日日新 SenseNova", Protocol: ProtocolOpenAI,
		BaseURL: "https://token.sensenova.cn/v1",
		Models:  []string{"sensenova-u1.6-lite", "sensenova-u1.5-lite", "sensenova-u1-fast", "sensenova-u1-pro"},
		DocsURL: "https://platform.sensenova.cn/docs",
	},
	{
		ID: "ark", Label: "火山方舟 Seedream", Protocol: ProtocolOpenAI,
		BaseURL: "https://ark.cn-beijing.volces.com/api/v3",
		Models:  []string{"doubao-seedream-4-0-250828", "doubao-seedream-5-0-lite"},
		DocsURL: "https://www.volcengine.com/docs/82379",
	},
	{
		ID: "openai", Label: "OpenAI Images", Protocol: ProtocolOpenAI,
		BaseURL: "https://api.openai.com/v1",
		Models:  []string{"gpt-image-1", "gpt-image-1-mini"},
		DocsURL: "https://platform.openai.com/docs/guides/images",
	},
	{
		ID: "gemini", Label: "Google Gemini", Protocol: ProtocolGemini,
		BaseURL: "https://generativelanguage.googleapis.com/v1beta",
		Models:  []string{"gemini-2.5-flash-image", "gemini-2.5-flash-image-preview"},
		DocsURL: "https://ai.google.dev/gemini-api/docs/image-generation",
	},
	{ID: "custom-openai", Label: "", Protocol: ProtocolOpenAI, Models: []string{}},
	{ID: "custom-gemini", Label: "", Protocol: ProtocolGemini, Models: []string{}},
}

var endpointIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// DefaultSettings starts with the branded presets so a fresh install only needs
// an API key; the custom templates are added from the preset buttons.
func DefaultSettings() Settings {
	endpoints := make([]Endpoint, 0, len(Presets))
	for _, p := range Presets {
		if p.Label == "" {
			continue
		}
		endpoints = append(endpoints, Endpoint{
			ID: p.ID, Label: p.Label, Protocol: p.Protocol, BaseURL: p.BaseURL, Models: append([]string(nil), p.Models...),
		})
	}
	return Settings{Endpoints: endpoints}
}

// SettingsPath is the image-generation settings file under Reasonix home.
func SettingsPath() string {
	return filepath.Join(config.ReasonixHomeDir(), settingsFile)
}

// LoadSettings reads the settings file, falling back to the built-in presets
// when it does not exist yet.
func LoadSettings() (Settings, error) {
	raw, err := os.ReadFile(SettingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return Settings{}, fmt.Errorf("read image generation settings: %w", err)
	}
	return NormalizeSettings(s), nil
}

// SaveSettings normalizes and writes the settings atomically with owner-only
// permissions, since the file sits beside credentials.
func SaveSettings(s Settings) error {
	s = NormalizeSettings(s)
	if err := validateSettings(s); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	path := SettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".image-gen-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// NormalizeSettings dedupes endpoints/models and clears a target that no longer
// names an endpoint and one of its models.
func NormalizeSettings(s Settings) Settings {
	seen := map[string]bool{}
	out := make([]Endpoint, 0, len(s.Endpoints))
	for _, e := range s.Endpoints {
		e.ID = strings.ToLower(strings.TrimSpace(e.ID))
		if e.ID == "" || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		e.Label = strings.TrimSpace(e.Label)
		if e.Label == "" {
			e.Label = e.ID
		}
		e.Protocol = strings.ToLower(strings.TrimSpace(e.Protocol))
		if e.Protocol == "" {
			e.Protocol = ProtocolOpenAI
		}
		e.BaseURL = strings.TrimSpace(e.BaseURL)
		models := make([]string, 0, len(e.Models))
		modelSeen := map[string]bool{}
		for _, m := range e.Models {
			m = strings.TrimSpace(m)
			if m == "" || modelSeen[m] {
				continue
			}
			modelSeen[m] = true
			models = append(models, m)
		}
		e.Models = models
		out = append(out, e)
	}
	s.Endpoints = out
	s.Image.EndpointID = strings.TrimSpace(s.Image.EndpointID)
	s.Image.Model = strings.TrimSpace(s.Image.Model)
	if !hasTargetModel(s.Endpoints, s.Image) {
		s.Image = Target{}
	}
	return s
}

func hasTargetModel(endpoints []Endpoint, target Target) bool {
	if target.EndpointID == "" || target.Model == "" {
		return false
	}
	for _, e := range endpoints {
		if e.ID != target.EndpointID {
			continue
		}
		for _, m := range e.Models {
			if m == target.Model {
				return true
			}
		}
	}
	return false
}

func validateSettings(s Settings) error {
	for _, e := range s.Endpoints {
		if !endpointIDRE.MatchString(e.ID) {
			return fmt.Errorf("image endpoint id %q must be lowercase letters, digits and dashes", e.ID)
		}
		if e.Protocol != ProtocolOpenAI && e.Protocol != ProtocolGemini {
			return fmt.Errorf("image endpoint %q: unsupported protocol %q", e.ID, e.Protocol)
		}
		if e.BaseURL != "" {
			u, err := url.Parse(e.BaseURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("image endpoint %q: base URL must be an http(s) address", e.ID)
			}
		}
	}
	return nil
}

// KeySlot names the credential-store entry for one endpoint. It is derived from
// the endpoint id so two endpoints never share a key.
func KeySlot(id string) string {
	stem := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		default:
			return '_'
		}
	}, strings.TrimSpace(id))
	stem = strings.Trim(stem, "_")
	if stem == "" {
		stem = "CUSTOM"
	}
	return "IMAGE_GEN_" + stem + "_API_KEY"
}
