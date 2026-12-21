package agent

import (
	"context"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/base/testenv"
	"reasonix/internal/contract/event"
	"reasonix/internal/contract/provider"
	"reasonix/internal/contract/tool"
	"reasonix/internal/state/sessionstore"
)

// blobOf returns content whose fixed token estimate is tokens (4 chars/token).
func blobOf(tokens int) string {
	return strings.Repeat("x", tokens*4)
}

func foldMsgs(msgs []provider.Message, budgets CompactionBudgets) int {
	a := New(&fakeProvider{}, tool.NewRegistry(), &sessionstore.Session{}, Options{CompactionBudgets: budgets}, event.Discard)
	return a.window().foldStart(msgs, 1)
}

func TestFoldStartTokenCap(t *testing.T) {
	sys := provider.Message{Role: provider.RoleSystem, Content: "sys"}
	user := func(s string) provider.Message { return provider.Message{Role: provider.RoleUser, Content: s} }
	asst := func(tokens int) provider.Message {
		return provider.Message{Role: provider.RoleAssistant, Content: blobOf(tokens)}
	}

	t.Run("whole turns under the cap stay verbatim", func(t *testing.T) {
		msgs := []provider.Message{sys, user("u1"), asst(1000), user("u2"), asst(1000), user("u3"), asst(1000)}
		if got := foldMsgs(msgs, CompactionBudgets{RecentKeep: 3, RecentKeepTokens: 10_000}); got != 1 {
			t.Fatalf("foldStart = %d, want 1: all three turns fit the cap", got)
		}
	})

	t.Run("tail over the cap starts at the newest fitting turn", func(t *testing.T) {
		msgs := []provider.Message{sys, user("u1"), asst(4000), user("u2"), asst(4000), user("u3"), asst(4000)}
		if got := foldMsgs(msgs, CompactionBudgets{RecentKeep: 3, RecentKeepTokens: 5000}); got != 5 {
			t.Fatalf("foldStart = %d, want 5: only the last turn fits 5000 tokens", got)
		}
	})

	t.Run("long turn is cut at a closed tool-call boundary", func(t *testing.T) {
		msgs := []provider.Message{
			sys,
			user("u1"),
			{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "c1", Name: "read", Arguments: "{}"}}},
			{Role: provider.RoleTool, ToolCallID: "c1", Content: blobOf(3000)},
			{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "c2", Name: "read", Arguments: "{}"}}},
			{Role: provider.RoleTool, ToolCallID: "c2", Content: blobOf(3000)},
			{Role: provider.RoleAssistant, Content: "done"},
		}
		got := foldMsgs(msgs, CompactionBudgets{RecentKeep: 1, RecentKeepTokens: 4000})
		if got != 4 {
			t.Fatalf("foldStart = %d, want 4: after the first closed tool group", got)
		}
		if msgs[got].Role != provider.RoleAssistant || len(msgs[got].ToolCalls) == 0 {
			t.Fatalf("cut at %d starts at %q, want the second assistant call", got, msgs[got].Role)
		}
	})

	t.Run("zero cap keeps the plain turn floor", func(t *testing.T) {
		msgs := []provider.Message{sys, user("u1"), asst(4000), user("u2"), asst(4000), user("u3"), asst(4000)}
		if got := foldMsgs(msgs, CompactionBudgets{RecentKeep: 1}); got != 5 {
			t.Fatalf("foldStart = %d, want 5 with no token cap", got)
		}
	})

	t.Run("fewer turns than keep folds nothing without a cap", func(t *testing.T) {
		msgs := []provider.Message{sys, user("u1"), asst(4000)}
		if got := foldMsgs(msgs, CompactionBudgets{RecentKeep: 3}); got != 1 {
			t.Fatalf("foldStart = %d, want 1: nothing precedes the kept turn", got)
		}
	})

	t.Run("fewer turns than keep still obeys the cap", func(t *testing.T) {
		msgs := []provider.Message{sys, user("u1"), asst(8000)}
		if got := foldMsgs(msgs, CompactionBudgets{RecentKeep: 3, RecentKeepTokens: 4000}); got != len(msgs) {
			t.Fatalf("foldStart = %d, want %d: the oversized turn folds whole", got, len(msgs))
		}
	})
}

func TestTokenCapFoldsAnOversizedSingleTurn(t *testing.T) {
	blob := blobOf(3000)
	msgs := func() []provider.Message {
		return []provider.Message{
			{Role: provider.RoleSystem, Content: "sys"},
			{Role: provider.RoleUser, Content: "do the whole job", CreatedAt: 7},
			{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "c1", Name: "read", Arguments: "{}"}}},
			{Role: provider.RoleTool, ToolCallID: "c1", Content: blob},
			{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "c2", Name: "read", Arguments: "{}"}}},
			{Role: provider.RoleTool, ToolCallID: "c2", Content: blob},
			{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "c3", Name: "read", Arguments: "{}"}}},
			{Role: provider.RoleTool, ToolCallID: "c3", Content: blob},
		}
	}
	fold := func(budgets CompactionBudgets) (*Agent, CompactionOutcome, CompactionNoopReason, error) {
		sess := &sessionstore.Session{Messages: slices.Clone(msgs())}
		a := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess, Options{
			ContextWindow: 128_000, CompactRatio: 0.85, CompactionBudgets: budgets, ArchiveDir: testenv.TempDir(t),
		}, event.Discard)
		a.window().activeTurnCreatedAt.Store(7)
		out, reason, err := a.window().compactToProjection(context.Background(), CompactionTriggerManual, "", compactionScope{ignoreThreshold: true, ignoreEconomics: true}, false)
		return a, out, reason, err
	}

	if _, out, reason, err := fold(CompactionBudgets{RecentKeep: 1}); err != nil || out != CompactionNoop || reason != NoopNoFoldableRegion {
		t.Fatalf("uncapped single turn = (%v, %q, %v), want noop %q", out, reason, err, NoopNoFoldableRegion)
	}

	a, out, reason, err := fold(CompactionBudgets{RecentKeep: 1, RecentKeepTokens: 4000})
	if err != nil || out != CompactionInstalled {
		t.Fatalf("capped single turn = (%v, %q, %v), want installed", out, reason, err)
	}
	visible := visibleContext(a)
	if !hasCompactionSummary(visible) {
		t.Fatalf("visible context carries no digest: %d messages", len(visible))
	}
	var tailTokens int
	summaryIdx := -1
	for i, m := range visible {
		if isCompactionSummary(m) {
			summaryIdx = i
			continue
		}
		if summaryIdx >= 0 {
			tailTokens += fixedTokenEstimate(m)
		}
	}
	if tailTokens > 4000 {
		t.Fatalf("visible tail after the digest is %d estimated tokens, want at most 4000", tailTokens)
	}
	if kept := strings.Count(joinContents(visible), blob); kept != 1 {
		t.Fatalf("visible context keeps %d big tool results, want only the newest one", kept)
	}
	if !strings.Contains(joinContents(visible), "do the whole job") {
		t.Fatal("the active request disappeared from the visible context")
	}
}
