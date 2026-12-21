package imagegen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// ToolName is the built-in tool the main conversation calls to draw images.
const ToolName = "image_generate"

// Tool draws with the endpoint and model the user picked in settings. The
// model supplies the per-call parameters and never sees the API key or can
// switch the model.
type Tool struct {
	WorkDir     string
	Service     *Service
	description string
}

// NewTool captures the configured target once in the tool description so the
// cache-stable tool block does not change while the user edits settings.
func NewTool(workDir string, service *Service) Tool {
	return Tool{WorkDir: workDir, Service: service, description: describe(service)}
}

func describe(service *Service) string {
	configured := ""
	if endpoint, _, ok := service.Target(); ok {
		configured = fmt.Sprintf(" Currently configured protocol: %s.", endpoint.Protocol)
	}
	return "Draw an image with the image model the user picked in Settings → Image generation, saving it into this task's folder under generated-images/. " +
		"The returned text names the saved file; include the markdown image link from the result in your final answer so the user sees it. " +
		"Use this whenever the user asks for a picture, poster, illustration, mockup, or icon rather than describing one in words. " +
		"The user chooses the provider and model and the API key stays in the host; do not ask for either. " +
		"Pass provider-specific request fields (watermark, seed, aspect ratio, resolution, quality, negative prompt, ...) in extra instead of asking the user: " +
		"for protocol openai-images, extra is merged into the /images/generations JSON body (for example {\"watermark\": false}, {\"seed\": 42}, {\"response_format\": \"url\"}, or a provider-only size value); " +
		"for protocol gemini, extra is merged into generationConfig (for example {\"imageConfig\": {\"aspectRatio\": \"16:9\", \"imageSize\": \"2K\"}}). " +
		"Only model, prompt and n cannot be set in extra. Fields are forwarded untouched; if the provider rejects one, read its error and adjust." + configured
}

func (Tool) Name() string   { return ToolName }
func (Tool) ReadOnly() bool { return false }

func (t Tool) Description() string { return t.description }

func (Tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"prompt":{"type":"string","minLength":1,"maxLength":4000,"description":"What to draw. Name the subject, style, lighting, composition, and any text that must appear verbatim."},"size":{"type":"string","maxLength":20,"description":"Optional canvas accepted by the configured provider, e.g. 1024x1024, 1536x1024, 1024x1536, 2048x2048, 2752x1536, 2K, 4K, or auto. Default 1024x1024."},"count":{"type":"integer","minimum":1,"maximum":4,"description":"How many variants to draw, 1 to 4. Default 1."},"extra":{"type":"object","description":"Optional provider-specific JSON fields forwarded untouched, e.g. {\"watermark\": false} or {\"seed\": 42}. Use the provider's own field names for the configured protocol. Do not put model, prompt or n here.","additionalProperties":true},"filename":{"type":"string","maxLength":64,"description":"Optional file stem, letters and digits only. Default is a timestamp."}},"required":["prompt"],"additionalProperties":false}`)
}

func (t Tool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var params struct {
		Prompt   string         `json:"prompt"`
		Size     string         `json:"size"`
		Count    *int           `json:"count"`
		Extra    map[string]any `json:"extra"`
		Filename string         `json:"filename"`
	}
	if err := json.Unmarshal(args, &params); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	req := Request{Prompt: params.Prompt, Size: params.Size, Filename: params.Filename, Extra: params.Extra}
	if params.Count != nil {
		req.Count = *params.Count
	}
	images, err := t.Service.Generate(ctx, t.WorkDir, req)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Saved %d image(s) with %s from %s", len(images), images[0].Model, images[0].Endpoint)
	if images[0].Size != "" {
		fmt.Fprintf(&b, " (%s)", images[0].Size)
	}
	b.WriteString(":\n")
	for _, img := range images {
		fmt.Fprintf(&b, "- path: %s\n", img.RelPath)
		fmt.Fprintf(&b, "  absolute: %s\n", img.Path)
		fmt.Fprintf(&b, "  markdown: ![generated image](%s)\n", img.RelPath)
	}
	b.WriteString("Include the markdown image link in your reply so the user sees the picture.")
	return b.String(), nil
}
