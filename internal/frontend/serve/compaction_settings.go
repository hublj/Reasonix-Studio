// compaction_settings.go — the compaction trigger as HTTP: what it is set to,
// and what the session is actually running under.
package serve

import (
	"encoding/json"
	"errors"
	"net/http"

	"reasonix/internal/session/control"
)

func (s *Server) registerCompactionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /compaction", s.compactionSettings)
	mux.HandleFunc("POST /compaction", s.saveCompactionSettings)
}

func (s *Server) compactionSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.ctl().CompactionSettings())
}

// saveCompactionSettings needs no rebuild: the stored bounds are read when the
// next session builds its compaction budgets. Absent fields stay untouched.
func (s *Server) saveCompactionSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RecentKeep       *int `json:"recent_keep"`
		RecentKeepTokens *int `json:"recent_keep_tokens"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		badBody(w)
		return
	}
	if body.RecentKeep != nil {
		if err := s.ctl().SaveRecentKeep(*body.RecentKeep); err != nil {
			if errors.Is(err, control.ErrRecentKeepOutOfRange) {
				saveFailed(w, http.StatusBadRequest, "compaction.recent_keep_out_of_range", err)
				return
			}
			saveFailed(w, http.StatusInternalServerError, "compaction.save_failed", err)
			return
		}
	}
	if body.RecentKeepTokens != nil {
		if err := s.ctl().SaveRecentKeepTokens(*body.RecentKeepTokens); err != nil {
			if errors.Is(err, control.ErrRecentKeepTokensOutOfRange) {
				saveFailed(w, http.StatusBadRequest, "compaction.recent_keep_tokens_out_of_range", err)
				return
			}
			saveFailed(w, http.StatusInternalServerError, "compaction.save_failed", err)
			return
		}
	}
	writeJSON(w, s.ctl().CompactionSettings())
}
