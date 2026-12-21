package serve

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"reasonix/internal/base/netclient"
	"reasonix/internal/contract/config"
	"reasonix/internal/tools/imagegen"
)

type imageGenEndpointView struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Protocol      string   `json:"protocol"`
	BaseURL       string   `json:"baseUrl"`
	Models        []string `json:"models"`
	KeyConfigured bool     `json:"keyConfigured"`
}

type imageGenView struct {
	Endpoints []imageGenEndpointView `json:"endpoints"`
	Image     imagegen.Target        `json:"image"`
	Presets   []imagegen.Preset      `json:"presets"`
}

func (s *Server) registerImageGenRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /image-gen", s.imageGenSettings)
	mux.HandleFunc("POST /image-gen/settings", s.saveImageGenSettings)
	mux.HandleFunc("POST /image-gen/key", s.saveImageGenKey)
	mux.HandleFunc("POST /image-gen/models", s.fetchImageGenModels)
	mux.HandleFunc("POST /image-gen/test", s.testImageGen)
}

func imageGenViewOf(settings imagegen.Settings) imageGenView {
	endpoints := make([]imageGenEndpointView, 0, len(settings.Endpoints))
	for _, e := range settings.Endpoints {
		endpoints = append(endpoints, imageGenEndpointView{
			ID: e.ID, Label: e.Label, Protocol: e.Protocol, BaseURL: e.BaseURL,
			Models: nonNilStrings(e.Models), KeyConfigured: config.CredentialStored(imagegen.KeySlot(e.ID)),
		})
	}
	return imageGenView{Endpoints: endpoints, Image: settings.Image, Presets: imagegen.Presets}
}

func (s *Server) imageGenSettings(w http.ResponseWriter, _ *http.Request) {
	settings, err := imagegen.LoadSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, imageGenViewOf(settings))
}

func (s *Server) saveImageGenSettings(w http.ResponseWriter, r *http.Request) {
	if !s.grants.at(r).providerEdit {
		refuse(w, http.StatusForbidden, "image_gen.editing_disabled", "image generation settings editing is not enabled on this server", nil)
		return
	}
	var body imagegen.Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		badBody(w)
		return
	}
	if body.Endpoints == nil {
		body.Endpoints = []imagegen.Endpoint{}
	}
	body = imagegen.NormalizeSettings(body)
	if err := imagegen.SaveSettings(body); err != nil {
		saveFailed(w, http.StatusBadRequest, "image_gen.invalid_settings", err)
		return
	}
	writeJSON(w, imageGenViewOf(body))
}

func (s *Server) saveImageGenKey(w http.ResponseWriter, r *http.Request) {
	if !s.grants.at(r).providerEdit {
		refuse(w, http.StatusForbidden, "image_gen.editing_disabled", "image generation settings editing is not enabled on this server", nil)
		return
	}
	var body struct {
		ID     string `json:"id"`
		APIKey string `json:"apiKey"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		badBody(w)
		return
	}
	settings, err := imagegen.LoadSettings()
	if err != nil {
		saveFailed(w, http.StatusInternalServerError, "image_gen.read_failed", err)
		return
	}
	id := strings.TrimSpace(body.ID)
	found := false
	for _, e := range settings.Endpoints {
		if e.ID == id {
			found = true
			break
		}
	}
	if !found {
		saveFailed(w, http.StatusBadRequest, "image_gen.invalid_settings", errors.New("unknown image endpoint"))
		return
	}
	slot := imagegen.KeySlot(id)
	key := strings.TrimSpace(body.APIKey)
	if key == "" {
		if err := config.RemoveCredential(slot); err != nil {
			saveFailed(w, http.StatusInternalServerError, "image_gen.save_key_failed", err)
			return
		}
	} else {
		if strings.ContainsAny(key, "\r\n\x00") {
			saveFailed(w, http.StatusBadRequest, "image_gen.save_key_failed", errors.New("API key must be a single line"))
			return
		}
		if _, err := config.SetCredential(slot, key); err != nil {
			saveFailed(w, http.StatusInternalServerError, "image_gen.save_key_failed", err)
			return
		}
	}
	writeJSON(w, imageGenViewOf(settings))
}

func (s *Server) fetchImageGenModels(w http.ResponseWriter, r *http.Request) {
	if !s.grants.at(r).providerEdit {
		refuse(w, http.StatusForbidden, "image_gen.editing_disabled", "image generation settings editing is not enabled on this server", nil)
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		badBody(w)
		return
	}
	spec := netclient.ProxySpec{Mode: netclient.ModeAuto}
	if cfg, err := config.Load(); err == nil && cfg != nil {
		spec = cfg.NetworkProxySpec()
	}
	models, err := imagegen.NewService(spec).FetchModels(r.Context(), strings.TrimSpace(body.ID))
	if err != nil {
		saveFailed(w, http.StatusBadRequest, "image_gen.models_failed", err)
		return
	}
	writeJSON(w, map[string]any{"models": models})
}

func (s *Server) testImageGen(w http.ResponseWriter, r *http.Request) {
	if !s.grants.at(r).providerEdit {
		refuse(w, http.StatusForbidden, "image_gen.editing_disabled", "image generation settings editing is not enabled on this server", nil)
		return
	}
	var body struct {
		ID    string `json:"id"`
		Model string `json:"model"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		badBody(w)
		return
	}
	spec := netclient.ProxySpec{Mode: netclient.ModeAuto}
	if cfg, err := config.Load(); err == nil && cfg != nil {
		spec = cfg.NetworkProxySpec()
	}
	result, err := imagegen.NewService(spec).TestEndpoint(r.Context(), body.ID, body.Model)
	if err != nil {
		saveFailed(w, http.StatusBadRequest, "image_gen.test_failed", err)
		return
	}
	writeJSON(w, result)
}
