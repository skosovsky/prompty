package openai

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

func TestResponsesNativeCacheCombination(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewTLSServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusBadRequest) },
		),
	)
	defer server.Close()
	provider := responseFixtureAdapter(server)
	provider.base.defaultModel = "other"
	p := &provider.base.profiles[0]
	for _, feature := range []string{prompty.CapabilityNativeStream, prompty.CapabilityCacheImplicit, "cache_control:prompt_cache_key"} {
		p.Capabilities[feature] = prompty.CapabilitySupported
	}
	p.ForbiddenCombinations = [][]string{{prompty.CapabilityNativeStream, prompty.CapabilityCacheImplicit}}
	exec := prompty.SimplePrompt("fixture")
	exec.ModelOptions = &prompty.ModelOptions{Model: "fixture"}
	exec.RequestCache = &prompty.CachePolicy{
		Mechanism: prompty.CacheImplicitPrefix,
		Mode:      prompty.CacheRequired,
		Provider:  "openai.responses",
		Controls:  prompty.JSONDocument(`{"prompt_cache_key":"document"}`),
	}

	stream := provider.CreateStream(t.Context(), prompty.RemoteResponseRequest{Execution: exec, Store: new(false)})
	for range stream.Events() {
	}

	require.ErrorIs(t, stream.Status().Err, adapter.ErrUnsupportedCombination)
	require.Zero(t, calls.Load())
}
