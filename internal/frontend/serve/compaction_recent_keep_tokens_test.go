package serve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"reasonix/internal/contract/config"
	"reasonix/internal/session/control"
)

func TestSaveRecentKeepTokensPersistsWithoutClobberingKeep(t *testing.T) {
	s := newProviderEditServer(t)
	srv := httptest.NewServer(operatorHandler(s))
	defer srv.Close()

	if got := readJSON[control.CompactionSettings](t, srv.URL, "/compaction"); got.RecentKeepTokens != 0 {
		t.Fatalf("unset recent_keep_tokens reads %d, want 0", got.RecentKeepTokens)
	}
	keep := postProvider(t, srv.URL, "/compaction", `{"recent_keep":2}`)
	keep.Body.Close()
	if keep.StatusCode != http.StatusOK {
		t.Fatalf("saving recent_keep = %d, want 200", keep.StatusCode)
	}

	bad := postProvider(t, srv.URL, "/compaction", `{"recent_keep_tokens":-1}`)
	var refusal struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(bad.Body).Decode(&refusal)
	bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest || refusal.Code != "compaction.recent_keep_tokens_out_of_range" {
		t.Fatalf("out-of-range save = %d %q, want 400 compaction.recent_keep_tokens_out_of_range", bad.StatusCode, refusal.Code)
	}
	if kept := config.LoadForEdit(config.UserConfigPath()).Agent.RecentKeepTokens; kept != 0 {
		t.Fatalf("a refused save still reached the file: recent_keep_tokens=%d", kept)
	}

	ok := postProvider(t, srv.URL, "/compaction", `{"recent_keep_tokens":20000}`)
	var body control.CompactionSettings
	_ = json.NewDecoder(ok.Body).Decode(&body)
	ok.Body.Close()
	if ok.StatusCode != http.StatusOK || body.RecentKeepTokens != 20000 || body.RecentKeep != 2 {
		t.Fatalf("save = %d %+v, want 200 with recent_keep_tokens 20000 and recent_keep 2 kept", ok.StatusCode, body)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	if cfg.Agent.RecentKeepTokens != 20000 || cfg.Agent.RecentKeep != 2 {
		t.Fatalf("user file holds recent_keep_tokens=%d recent_keep=%d, want 20000 and 2", cfg.Agent.RecentKeepTokens, cfg.Agent.RecentKeep)
	}
}
