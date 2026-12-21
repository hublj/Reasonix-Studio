package control

import (
	"errors"
	"fmt"

	"reasonix/internal/contract/config"
)

// MaxRecentKeep is the most user turns a fold leaves verbatim; the settings
// screen offers 0 through this many.
const MaxRecentKeep = 3

// MaxRecentKeepTokens is the largest verbatim-tail cap the settings accept.
const MaxRecentKeepTokens = 1_000_000_000

// ErrRecentKeepOutOfRange marks a keep count the fold cannot honour.
var ErrRecentKeepOutOfRange = errors.New("recent keep out of range")

// ErrRecentKeepTokensOutOfRange marks a tail cap the settings refuse.
var ErrRecentKeepTokensOutOfRange = errors.New("recent keep tokens out of range")

// CompactionSettings is the compaction trigger as configured and as the
// session is actually running under it.
type CompactionSettings struct {
	Ratio float64 `json:"ratio"`
	// ContextWindow is the window in force, zero when nobody declared one —
	// which is also what turns automatic maintenance off entirely.
	ContextWindow int `json:"context_window"`
	// Trigger is the boundary this session folds at, read from the agent
	// rather than recomputed here: two implementations of one rule is how the
	// number a user reads stops matching the one that fires.
	Trigger int `json:"trigger"`
	// RecentKeep is the stored count, not the one this session folds under:
	// the budgets are built with the session, so a save reaches the next one.
	RecentKeep int `json:"recent_keep"`
	// RecentKeepTokens caps the verbatim tail in estimated tokens; 0 = uncapped.
	RecentKeepTokens int    `json:"recent_keep_tokens"`
	Path             string `json:"path"`
}

// CompactionSettings reports the fold bounds for this session.
func (c *Controller) CompactionSettings() CompactionSettings {
	path := config.UserConfigPath()
	cfg := config.LoadForEdit(path)
	out := CompactionSettings{
		Ratio:            c.CompactRatio(),
		RecentKeep:       cfg.Agent.RecentKeep,
		RecentKeepTokens: cfg.Agent.RecentKeepTokens,
		Path:             path,
	}
	if c.executor != nil {
		out.ContextWindow = c.executor.ContextWindow()
		out.Trigger = c.executor.CompactTrigger()
	}
	return out
}

// SaveRecentKeep persists how many user turns a fold leaves verbatim. The
// count is read when a session builds its budgets, so the change reaches the
// next session rather than a fold already planning.
func (c *Controller) SaveRecentKeep(keep int) error {
	if keep < 0 || keep > MaxRecentKeep {
		return fmt.Errorf("%w: recent_keep must be between 0 and %d", ErrRecentKeepOutOfRange, MaxRecentKeep)
	}
	unlock := config.LockUserConfigEdits()
	defer unlock()
	path := config.UserConfigPath()
	cfg := config.LoadForEdit(path)
	cfg.Agent.RecentKeep = keep
	return cfg.SaveTo(path)
}

// SaveRecentKeepTokens persists the token cap on the verbatim recent tail.
// Zero means uncapped; the cap is read when the next session builds its budgets.
func (c *Controller) SaveRecentKeepTokens(tokens int) error {
	if tokens < 0 || tokens > MaxRecentKeepTokens {
		return fmt.Errorf("%w: recent_keep_tokens must be between 0 and %d", ErrRecentKeepTokensOutOfRange, MaxRecentKeepTokens)
	}
	unlock := config.LockUserConfigEdits()
	defer unlock()
	path := config.UserConfigPath()
	cfg := config.LoadForEdit(path)
	cfg.Agent.RecentKeepTokens = tokens
	return cfg.SaveTo(path)
}
