package otelprompty

import (
	"slices"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

// Negative counts are private omission sentinels. The original usage and its
// presence set stay available to the host, including on an inconsistent report.
func inclusiveTokens(provider string, u prompty.Usage) (int, int) {
	input, output := u.PromptTokens, u.CompletionTokens
	complete := u.Availability() == prompty.UsageKnown
	known := func(c prompty.UsageCounter) bool { return slices.Contains(u.Known, c) }
	switch {
	case provider == "gemini":
		input, output = geminiTokens(u)
	case complete && u.TotalTokens-input != output:
		// In particular, a raw Gemini parser has no attested profile. Its candidates
		// and thoughts may be separate even when candidates outnumber thoughts.
		return -1, -1
	case provider == "" && !complete && u.Mode == prompty.UsageCumulative:
		// The raw parser cannot attest to the composition of a partial snapshot.
		if input > 0 {
			input = -1
		}
		if output > 0 {
			output = -1
		}
	case provider == "" && known(prompty.UsageReasoning) && u.CompletionTokensReasoning > 0 && !complete:
		output = -1
	}
	if known(prompty.UsageTotal) && exceedsTotal(u, input, output) {
		return -1, -1
	}
	if known(prompty.UsageCacheRead) && u.PromptTokensCached > input ||
		known(prompty.UsageCacheWrite) && u.PromptTokensCacheCreation > input {
		input = -1
	}
	if known(prompty.UsageReasoning) && u.CompletionTokensReasoning > output {
		output = -1
	}
	return input, output
}

// A missing primary count is bounded below by each of its known subsets.
// With both primaries present, reject a bad subset only on its own side.
func exceedsTotal(u prompty.Usage, input, output int) bool {
	known := func(c prompty.UsageCounter) bool { return slices.Contains(u.Known, c) }
	if !known(prompty.UsagePrompt) {
		input = 0
		if known(prompty.UsageCacheRead) {
			input = max(input, u.PromptTokensCached)
		}
		if known(prompty.UsageCacheWrite) {
			input = max(input, u.PromptTokensCacheCreation)
		}
	} else {
		input = max(input, u.PromptTokens)
	}
	if !known(prompty.UsageCompletion) {
		output = 0
		if known(prompty.UsageReasoning) {
			output = max(output, u.CompletionTokensReasoning)
		}
	} else {
		output = max(output, u.CompletionTokens)
	}
	return input > u.TotalTokens || output > u.TotalTokens-max(input, 0)
}

// Gemini v1.85.0 reports disjoint candidates and thoughts. Its total also
// includes tool-use prompt tokens, which have no separate portable field.
func geminiTokens(u prompty.Usage) (int, int) {
	if !slices.Contains(u.Known, prompty.UsageCompletion) {
		return -1, -1
	}
	complete := u.Availability() == prompty.UsageKnown
	if !slices.Contains(u.Known, prompty.UsageReasoning) {
		if complete && u.TotalTokens-u.PromptTokens == u.CompletionTokens {
			return u.PromptTokens, u.CompletionTokens
		}
		return -1, -1
	}
	output, err := adapter.SumUsageCounters(int64(u.CompletionTokens), int64(u.CompletionTokensReasoning))
	if err != nil {
		return -1, -1
	}
	if !complete {
		return -1, output
	}
	input := u.TotalTokens - output
	if input < u.PromptTokens {
		return -1, -1
	}
	return input, output
}
