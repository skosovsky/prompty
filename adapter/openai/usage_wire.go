package openai

import (
	"encoding/json"
	"strconv"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

// Read wire integers before SDK coercion can turn a fractional charge into
// a known token count. Independent valid observations survive a bad field.
func wireUsage(source, input, output string) (prompty.Usage, error) {
	var usage prompty.Usage
	usage.Mode = prompty.UsageCumulative
	if source == "null" {
		return usage, nil
	}
	if !uniqueResponseJSON([]byte(source)) {
		return usage, prompty.ErrUsage
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(source), &fields) != nil || fields == nil {
		return usage, prompty.ErrUsage
	}
	var failure error
	for _, field := range []struct {
		key, parent string
		counter     prompty.UsageCounter
		destination *int
	}{
		{input, "", prompty.UsagePrompt, &usage.PromptTokens},
		{output, "", prompty.UsageCompletion, &usage.CompletionTokens},
		{"total_tokens", "", prompty.UsageTotal, &usage.TotalTokens},
		{"cached_tokens", input + "_details", prompty.UsageCacheRead, &usage.PromptTokensCached},
		{"reasoning_tokens", output + "_details", prompty.UsageReasoning, &usage.CompletionTokensReasoning},
	} {
		values := fields
		if field.parent != "" {
			parent, present := fields[field.parent]
			if !present {
				continue
			}
			values = nil
			if json.Unmarshal(parent, &values) != nil || values == nil {
				failure = prompty.ErrUsage
				continue
			}
		}
		raw, present := values[field.key]
		if !present {
			continue
		}
		n, err := strconv.ParseInt(string(raw), 10, 64)
		count, rangeErr := adapter.SumUsageCounters(n)
		if err != nil || rangeErr != nil {
			failure = prompty.ErrUsage
			continue
		}
		*field.destination = count
		usage.Known = append(usage.Known, field.counter)
	}
	return usage, failure
}
