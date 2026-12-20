package prompty

import "strings"

// Validate caller-supplied constraints against the reported selection. A
// capability check alone cannot prove which cache controls were selected.
func correlationCache(exec *PromptExecution, report ExecutionDiagnostics, checked map[string]int) bool {
	decisions := cacheDecisionsByPath(report.Cache)
	if decisions == nil {
		return false
	}
	visit := func(path string, policy *CachePolicy) (bool, error) {
		decision, ok := decisions[path]
		if !ok || decision.Disposition != CacheAccepted {
			if policy.Mode == CacheRequired {
				return false, ErrCacheRequirement
			}
			return true, nil
		}
		if policy.Mechanism != decision.Mechanism ||
			(policy.Provider != "" && policy.Provider != report.Profile.Provider) {
			return false, ErrCacheRequirement
		}
		if !checkCacheFeatures(policy, exec.Requirements.Override, checked) {
			return false, ErrCacheRequirement
		}
		delete(decisions, path)
		return true, nil
	}
	if exec.RequestCache != nil {
		if _, err := visit("/request_cache", exec.RequestCache); err != nil {
			return false
		}
	}
	if err := visitEffectivePolicies(exec.Messages, visit); err != nil {
		return false
	}
	for _, d := range decisions {
		if d.Disposition == CacheAccepted {
			return false
		}
	}
	return true
}

func checkCacheFeatures(policy *CachePolicy, profile *CapabilityProfile, checked map[string]int) bool {
	feature := CapabilityCacheImplicit
	if policy.Mechanism == CacheBlockMarker {
		feature = CapabilityCacheMarker
	}
	features := []string{feature}
	if len(policy.Controls) > 0 {
		controls, err := JSONDocumentAsMap(policy.Controls)
		if err != nil {
			return false
		}
		for key := range controls {
			features = append(features, "cache_control:"+key)
		}
	}
	for _, key := range features {
		if profile != nil && profile.Capabilities[key] != CapabilitySupported {
			return false
		}
		checked[key] = 1
	}
	return true
}

type correlationEvidence struct {
	capabilities map[string]int
	media        map[string]int
	options      bool
}

func correlationChecks(checks []RequirementCheck) *correlationEvidence {
	evidence := &correlationEvidence{capabilities: make(map[string]int), media: make(map[string]int), options: false}
	for _, check := range checks {
		if check.Status != CapabilitySupported {
			return nil
		}
		switch check.Kind {
		case CheckCapability:
			evidence.capabilities[check.Requirement]++
		case CheckMIME:
			if !strings.HasPrefix(check.Requirement, "input_mime:") &&
				!strings.HasPrefix(check.Requirement, "output_mime:") {
				return nil
			}
			evidence.media[check.Requirement]++
		case CheckModelOptions:
			if evidence.options || check.Requirement != "model_options" {
				return nil
			}
			evidence.options = true
		default:
			return nil
		}
	}
	return evidence
}

func correlationOptions(profile *CapabilityProfile, options bool) bool {
	if profile == nil || len(profile.ModelOptionsSchema) == 0 {
		return true
	}
	if !options {
		return false
	}
	// The adapter applies defaults (including maximum tokens) before
	// validating options. Only its check covers the effective request.
	return profile.ModelOptionsSchema.IsValid() && strings.TrimSpace(string(profile.ModelOptionsSchema)) != "false"
}

func cacheDecisionsByPath(cache []CacheDecision) map[string]CacheDecision {
	decisions := make(map[string]CacheDecision, len(cache))
	for _, d := range cache {
		if _, exists := decisions[d.Path]; exists {
			return nil
		}
		decisions[d.Path] = d
	}
	return decisions
}

// A message default does not apply when every block sets its own policy.
// Keep required policies on individual blocks and on partially inherited messages.
func visitEffectivePolicies(messages []ChatMessage, visit func(string, *CachePolicy) (bool, error)) error {
	work := cloneMessages(messages)
	for i, msg := range work {
		inherited, err := MessageInheritsCachePolicy(msg)
		if err != nil {
			return err
		}
		if !inherited {
			work[i].CachePolicy = nil
		}
	}
	return RewriteCachePolicies(work, visit)
}

func consumeCheck(checked map[string]int, key string) bool {
	if checked[key] == 0 {
		return false
	}
	checked[key]--
	return true
}
