package boot

import (
	"testing"

	"reasonix/internal/contract/config"
)

func TestCompactionBudgetsCarryRecentKeepAndItsTokenCap(t *testing.T) {
	cfg := config.Default()
	cfg.Agent.RecentKeep = 2
	cfg.Agent.RecentKeepTokens = 20000
	got := compactionBudgets(cfg)
	if got.RecentKeep != 2 || got.RecentKeepTokens != 20000 {
		t.Fatalf("budgets = %+v, want recent_keep 2 and recent_keep_tokens 20000", got)
	}
}
