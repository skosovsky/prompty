package compat_test

import (
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/prompty"
)

func TestFinalTokenBudgetPresence(t *testing.T) {
	// Arrange. The fixture defines one unit as one input or output token, ignoring prices.
	for _, tc := range []struct {
		name      string
		usage     prompty.Usage
		liability float64
	}{
		{"partial", prompty.Usage{Known: []prompty.UsageCounter{prompty.UsagePrompt}}, 10},
		{"both_zero", prompty.Usage{Known: []prompty.UsageCounter{prompty.UsagePrompt, prompty.UsageCompletion}}, 0},
		{"both_known", prompty.Usage{PromptTokens: 2, CompletionTokens: 3, Known: []prompty.UsageCounter{prompty.UsagePrompt, prompty.UsageCompletion}}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := evaly.NewMemoryBudget(10)
			if err != nil {
				t.Fatal(err)
			}
			r, err := b.Reserve(t.Context(), "trial", 10)
			if err != nil {
				t.Fatal(err)
			}
			if err = b.Claim(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			// Act. Use only the final snapshot, never sum cumulative frames.
			observation := mapped(tc.usage)
			if err = observation.Validate(); err != nil {
				t.Fatal(err)
			}
			var usage evaly.Usage
			if observation.InputTokens.Present && observation.OutputTokens.Present {
				usage = evaly.Usage{Known: true, Units: float64(observation.InputTokens.Value + observation.OutputTokens.Value)}
			}
			err = b.Reconcile(t.Context(), r, usage)
			// Assert.
			if err != nil || b.Used() != tc.liability {
				t.Fatalf("retained=%v err=%v", b.Used(), err)
			}
		})
	}
}
