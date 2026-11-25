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

// saveCompactionSettings needs no rebuild: the stored count is read when the
// next session builds its compaction budgets.
func (s *Server) saveCompactionSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RecentKeep int `json:"recent_keep"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		badBody(w)
		return
	}
	if err := s.ctl().SaveRecentKeep(body.RecentKeep); err != nil {
		if errors.Is(err, control.ErrRecentKeepOutOfRange) {
			saveFailed(w, http.StatusBadRequest, "compaction.recent_keep_out_of_range", err)
			return
		}
		saveFailed(w, http.StatusInternalServerError, "compaction.save_failed", err)
		return
	}
	writeJSON(w, s.ctl().CompactionSettings())
}
