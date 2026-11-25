package serve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"reasonix/internal/contract/config"
	"reasonix/internal/session/control"
)

func TestSaveRecentKeepPersistsAndRefusesOutOfRange(t *testing.T) {
	s := newProviderEditServer(t)
	srv := httptest.NewServer(operatorHandler(s))
	defer srv.Close()

	if got := readJSON[control.CompactionSettings](t, srv.URL, "/compaction"); got.RecentKeep != 0 {
		t.Fatalf("unset recent_keep reads %d, want 0", got.RecentKeep)
	}
	bad := postProvider(t, srv.URL, "/compaction", `{"recent_keep":4}`)
	var refusal struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(bad.Body).Decode(&refusal)
	bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest || refusal.Code != "compaction.recent_keep_out_of_range" {
		t.Fatalf("out-of-range save = %d %q, want 400 compaction.recent_keep_out_of_range", bad.StatusCode, refusal.Code)
	}
	if kept := config.LoadForEdit(config.UserConfigPath()).Agent.RecentKeep; kept != 0 {
		t.Fatalf("a refused save still reached the file: recent_keep=%d", kept)
	}
	ok := postProvider(t, srv.URL, "/compaction", `{"recent_keep":2}`)
	var body control.CompactionSettings
	_ = json.NewDecoder(ok.Body).Decode(&body)
	ok.Body.Close()
	if ok.StatusCode != http.StatusOK || body.RecentKeep != 2 {
		t.Fatalf("save = %d %+v, want 200 with recent_keep 2", ok.StatusCode, body)
	}
	if kept := config.LoadForEdit(config.UserConfigPath()).Agent.RecentKeep; kept != 2 {
		t.Fatalf("user file holds recent_keep=%d, want 2", kept)
	}
}
