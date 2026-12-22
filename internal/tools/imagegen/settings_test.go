package imagegen

import (
	"encoding/json"
	"testing"
)

// The settings screen spreads each preset's models into a new endpoint, so a
// custom template that serialized as "models": null (a nil Go slice) made the
// click throw before anything was sent. Every preset must carry an array.
func TestCustomPresetsMarshalModelsAsArray(t *testing.T) {
	raw, err := json.Marshal(Presets)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []struct {
		ID     string            `json:"id"`
		Models []json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, p := range decoded {
		if p.Models == nil {
			t.Errorf("preset %q serialized models as null, want an array", p.ID)
		}
	}
}