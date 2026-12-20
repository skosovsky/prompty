package gemini

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

func TestMediaCombinationWithNativeAndCache(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusBadRequest) },
		),
	)
	defer server.Close()
	exec := mediaResultExecution(prompty.MediaPart{MediaType: "image", MIMEType: "image/png", Data: []byte("fixture")})
	exec.ModelOptions = &prompty.ModelOptions{Model: "fixture"}
	for _, backend := range []genai.Backend{genai.BackendGeminiAPI, genai.BackendVertexAI} {
		adp := mediaResultFixtureAdapter(t, server, backend)
		adp.defaultModel = "other"
		adp.profiles[0].ForbiddenCombinations = [][]string{
			{prompty.CapabilityNativeStream, CapabilityFunctionResultMedia},
		}

		stream := adapter.NewClient(adp).ExecuteStream(t.Context(), exec, prompty.StreamNative)
		for range stream.Events() {
		}

		require.ErrorIs(t, stream.Status().Err, adapter.ErrUnsupportedCombination)
		require.Zero(t, calls.Load())

		adp.profiles[0].ForbiddenCombinations = nil
		explicit := exec.Clone()
		explicit.Requirements.Capabilities = []string{prompty.CapabilityNativeStream}
		_, err := adapter.Prepare(adp, explicit, prompty.StreamNative)
		require.NoError(t, err)
	}
	manager := cacheResourceFixtureManager(t, server)
	profile := &manager.base.profiles[0]
	profile.Capabilities[CapabilityFunctionResultMedia] = prompty.CapabilitySupported
	profile.InputMIME = []string{"image/png", "image/jpeg"}
	profile.ForbiddenCombinations = [][]string{{prompty.CapabilityCacheCreate, CapabilityFunctionResultMedia}}

	_, err := manager.Create(
		t.Context(),
		prompty.CacheResourceCreateRequest{Execution: exec, Expiry: prompty.CacheResourceExpiry{TTL: time.Hour}},
	)

	require.ErrorIs(t, err, adapter.ErrUnsupportedCombination)
	require.Zero(t, calls.Load())
}

func TestExplicitNativeSchemaMode(t *testing.T) {
	t.Parallel()
	adp, calls, _ := nativeSchemaFixture(t, "{}")
	profile := &adp.profiles[0]
	profile.Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	exec := prompty.SimplePrompt("fixture")
	exec.ModelOptions = &prompty.ModelOptions{Model: profile.Identity.Model}
	exec.Requirements.Capabilities = []string{prompty.CapabilityNativeStream}
	exec.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(`{"type":"object"}`)}

	_, err := adapter.Prepare(adp, exec, prompty.StreamNative)
	_, syncErr := adapter.Prepare(adp, exec, "")

	require.NoError(t, err)
	require.ErrorIs(t, syncErr, adapter.ErrUnsupportedCapability)
	require.Zero(t, calls.Load())
}

func TestCacheToolsDoNotRequireGenerationOptions(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(
			w,
			`{"name":"cachedContents/fixture","model":"models/fixture","expireTime":%q}`,
			time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
		)
	}))
	defer server.Close()
	for _, native := range []bool{false, true} {
		manager := cacheResourceFixtureManager(t, server)
		manager.base.nativeJSONSchema = native
		manager.base.defaultModel = ""
		profile := &manager.base.profiles[0]
		profile.ModelOptionsSchema = []byte(`{"type":"object","required":["max_tokens"]}`)
		profile.Capabilities[CapabilityFunctionResultMedia] = prompty.CapabilitySupported
		profile.InputMIME = []string{"image/png", "image/jpeg"}
		exec := mediaResultExecution(
			prompty.MediaPart{MediaType: "image", MIMEType: "image/png", Data: []byte("fixture")},
		)
		if native {
			exec = prompty.SimplePrompt("fixture")
			exec.Tools = []prompty.ToolDefinition{{Name: "lookup", Parameters: []byte(`{"type":"object"}`)}}
		}
		exec.ModelOptions = &prompty.ModelOptions{Model: "fixture"}

		_, genErr := adapter.Prepare(manager.base, exec, "")
		_, err := manager.Create(
			t.Context(),
			prompty.CacheResourceCreateRequest{Execution: exec, Expiry: prompty.CacheResourceExpiry{TTL: time.Hour}},
		)

		require.ErrorContains(t, genErr, "model_options")
		require.NoError(t, err)
		require.Equal(t, int32(1), calls.Swap(0))
	}
}

func TestVertexPartialArgumentsRequireNativeGeneration(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusBadRequest) },
		),
	)
	defer server.Close()
	a := mediaResultFixtureAdapter(t, server, genai.BackendVertexAI)
	p := &a.profiles[0]
	p.Capabilities[CapabilityIncrementalToolArguments] = prompty.CapabilitySupported
	p.Capabilities[prompty.CapabilityCacheCreate] = prompty.CapabilitySupported
	exec := partialExecution()
	manager := NewCacheResources(
		"account-fixture",
		WithClient(a.client),
		WithModel("fixture"),
		WithProfiles(a.endpoint, *p),
	)

	_, err := manager.Create(
		t.Context(),
		prompty.CacheResourceCreateRequest{Execution: exec, Expiry: prompty.CacheResourceExpiry{TTL: time.Hour}},
	)
	_, syncErr := adapter.Prepare(a, exec, "")
	_, bufferedErr := adapter.Prepare(a, exec, prompty.StreamBuffered)
	_, nativeErr := adapter.Prepare(a, exec, prompty.StreamNative)

	require.ErrorIs(t, err, adapter.ErrUnsupportedCapability)
	require.ErrorIs(t, syncErr, adapter.ErrUnsupportedCapability)
	require.ErrorIs(t, bufferedErr, adapter.ErrUnsupportedCapability)
	require.NoError(t, nativeErr)
	require.Zero(t, calls.Load())
}

func TestGenerationRejectsConflictingMIMEAndCacheTools(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusBadRequest) },
		),
	)
	defer server.Close()
	m := cacheResourceFixtureManager(t, server)
	p := m.base.profiles[0]
	p.Capabilities[prompty.CapabilityCacheReuse] = prompty.CapabilitySupported
	p.Capabilities[prompty.CapabilityStructuredOutput] = prompty.CapabilitySupported
	p.OutputMIME = []string{"text/plain", "application/json"}
	a := New(
		WithClient(m.base.client),
		WithModel("fixture"),
		WithProfiles(server.URL, p),
		WithCacheAccountBinding("account-fixture"),
	)
	h := cacheResourceTestHandle(server.URL)
	cached := prompty.SimplePrompt("fixture")
	cached.CacheResource = &h
	cached.ModelOptions = &prompty.ModelOptions{ProviderSettings: []byte(`{"gemini_search_grounding":true}`)}
	schema := prompty.SimplePrompt("fixture")
	schema.Requirements.OutputMIME = []string{"text/plain"}
	schema.ResponseFormat = &prompty.SchemaDefinition{Schema: []byte(`{"type":"object"}`)}

	_, cacheErr := adapter.NewClient(a).Execute(t.Context(), cached)
	_, mimeErr := adapter.NewClient(a).Execute(t.Context(), schema)

	require.ErrorIs(t, cacheErr, prompty.ErrCacheRequirement)
	require.ErrorIs(t, mimeErr, adapter.ErrUnsupportedCapability)
	require.Zero(t, calls.Load())
}

func TestCacheModelQualification(t *testing.T) {
	t.Parallel()
	cfg := genai.ClientConfig{Backend: genai.BackendVertexAI, Project: "project", Location: "region"}
	prefix := "projects/project/locations/region/publishers/"
	for id, wire := range map[string]string{"fixture": "google/models/fixture", "other/fixture": "other/models/fixture", "models/fixture": "google/models/fixture", "publishers/other/models/fixture": "other/models/fixture"} {
		observed := prefix + wire
		require.True(t, matchesCacheModel(cfg, id, observed))
		require.False(t, matchesCacheModel(cfg, id, "projects/foreign/locations/region/publishers/"+wire))
	}
}

func TestVertexCacheResourceBinding(t *testing.T) {
	t.Parallel()
	cfg := genai.ClientConfig{Backend: genai.BackendVertexAI, Project: "ours", Location: "region"}

	require.True(t, matchesVertexCacheName(cfg, "projects/ours/locations/region/cachedContents/cache"))
	require.False(t, matchesVertexCacheName(cfg, "projects/foreign/locations/region/cachedContents/cache"))
	require.False(t, matchesVertexCacheName(cfg, "projects/ours/locations/other/cachedContents/cache"))
}

func TestModelPathRejectedBeforeDispatch(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	base, _ := batchOperationFixture(t, server)
	for _, id := range []string{"v1beta/fixture", "models/v1beta/fixture", "models/", "ab%63", "ab/./c", "ab//c", "a/../b", "/abc", "a:b", "a?b", "abc#def", "demo-{api_version}", "bad}", ".;x", "models/.;y"} {
		p := prompty.CloneCapabilityProfile(base.profiles[0])
		p.Identity.Model = id
		p.Capabilities[prompty.CapabilityCacheCreate] = prompty.CapabilitySupported
		opts := []Option{WithClient(base.client), WithProfiles(server.URL, p), WithModel(id)}
		a := New(opts...)
		files := &batchFixtureFiles{
			binding: prompty.BatchFileBinding{
				Provider:       "gemini",
				Endpoint:       server.URL,
				AccountBinding: "account-fixture",
			},
		}
		manager := NewFileBatches("account-fixture", files, BatchFileOptions{}, opts...)
		in, _ := inlineBatchFixtureInputs()
		in.Items = in.Items[:1]
		in.Items[0].Execution = prompty.SimplePrompt("fixture")

		cache := NewCacheResources("account-fixture", opts...)
		req := prompty.CacheResourceCreateRequest{
			Execution: prompty.SimplePrompt("fixture"),
			Expiry:    prompty.CacheResourceExpiry{TTL: time.Hour},
		}
		// Act
		_, createErr := cache.Create(t.Context(), req)
		_, syncErr := adapter.NewClient(a).Execute(t.Context(), in.Items[0].Execution)
		_, batchErr := manager.Submit(t.Context(), in)
		_, rawErr := a.Execute(t.Context(), &Request{Model: id})

		// Assert
		require.ErrorIs(t, createErr, adapter.ErrInvalidModel, id)
		require.ErrorIs(t, syncErr, adapter.ErrInvalidModel, id)
		require.Error(t, batchErr, id)
		require.ErrorIs(t, rawErr, adapter.ErrInvalidModel, id)
		require.Zero(t, files.uploads)
		require.Zero(t, calls.Load())
	}
}

func TestDeveloperModelCollections(t *testing.T) {
	t.Parallel()
	cfg := genai.ClientConfig{Backend: genai.BackendGeminiAPI}

	require.True(t, matchesCacheModel(cfg, "fixture", "models/fixture"))
	require.True(t, matchesCacheModel(cfg, "group/fixture", "models/group/fixture"))
	require.True(t, matchesCacheModel(cfg, "models/fixture", "fixture"))
	require.False(t, matchesCacheModel(cfg, "models/group/fixture", "models/other/fixture"))
	require.False(t, matchesCacheModel(cfg, "models/tunedModels/fixture", "tunedModels/fixture"))
	require.False(t, matchesCacheModel(cfg, "models/group/fixture", "models/models/group/fixture"))
	require.True(t, matchesCacheModel(cfg, "tunedModels/fixture", "tunedModels/fixture"))
	require.False(t, matchesCacheModel(cfg, "tunedModels/fixture", "models/tunedModels/fixture"))
	require.False(t, matchesCacheModel(cfg, "tunedModels/fixture", "fixture"))
}

func TestDuplicateBudgetFailsBeforeTransport(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	base, _ := batchOperationFixture(t, server)
	p := prompty.CloneCapabilityProfile(base.profiles[0])
	p.Capabilities[prompty.CapabilityReasoning] = prompty.CapabilitySupported
	p.ModelOptionsSchema = prompty.JSONDocument(
		`{"type":"object","properties":{"provider_settings":{"properties":{"thinking_budget":{"maximum":512}}}}}`,
	)
	a := New(WithClient(base.client), WithProfiles(server.URL, p), WithModel(p.Identity.Model))
	e := prompty.SimplePrompt("fixture")
	e.ModelOptions = &prompty.ModelOptions{
		ProviderSettings: prompty.JSONDocument(`{"thinking_budget":1536,"thinking_\u0062udget":256}`),
	}

	_, preErr := adapter.Prepare(a, e, "")
	_, err := adapter.NewClient(a).Execute(t.Context(), e)

	require.Error(t, preErr)
	require.Error(t, err)
	require.Zero(t, calls.Load())
}

func TestVertexCacheGenerationAgreement(t *testing.T) {
	t.Parallel()
	cfg := genai.ClientConfig{Backend: genai.BackendVertexAI, Project: "ours", Location: "region"}
	collection := cfg
	collection.HTTPOptions.BaseURLResourceScope = genai.ResourceScopeCollection

	require.False(t, cacheGenerationAligned(cfg, "models/fixture"))
	require.True(t, cacheGenerationAligned(cfg, "fixture"))
	require.True(t, cacheGenerationAligned(cfg, "publishers/google/models/fixture"))
	require.False(t, cacheGenerationAligned(collection, "fixture"))
	require.True(t, cacheGenerationAligned(collection, "projects/ours/locations/region/models/fixture"))
	require.True(t, cacheGenerationAligned(genai.ClientConfig{Backend: genai.BackendGeminiAPI}, "models/fixture"))
}

func TestVertexAmbiguousCacheRejectedBeforeHTTP(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	sdk, err := genai.NewClient(t.Context(), &genai.ClientConfig{
		Backend: genai.BackendVertexAI, Project: "ours", Location: "region", HTTPClient: server.Client(),
		HTTPOptions: genai.HTTPOptions{BaseURL: server.URL, APIVersion: "v1beta1"},
	})
	require.NoError(t, err)
	endpoint := "vertex+" + server.URL
	h := cacheResourceTestHandle(endpoint)
	h.Identity.Model = "models/fixture"
	h.ProviderID = "projects/ours/locations/region/cachedContents/fixture"
	p := prompty.CapabilityProfile{
		Identity:   h.Identity,
		Provenance: "fixture",
		Capabilities: map[string]prompty.CapabilitySupport{
			prompty.CapabilityCacheCreate: prompty.CapabilitySupported,
			prompty.CapabilityCacheReuse:  prompty.CapabilitySupported,
		},
	}
	options := []Option{
		WithClient(sdk),
		WithModel(h.Identity.Model),
		WithProfiles(endpoint, p),
		WithCacheAccountBinding(h.AccountBinding),
	}
	request := prompty.CacheResourceCreateRequest{
		Execution: prompty.SimplePrompt("fixture"),
		Expiry:    prompty.CacheResourceExpiry{TTL: time.Hour},
	}
	e := prompty.SimplePrompt("fixture")
	e.CacheResource = &h

	_, createErr := NewCacheResources(h.AccountBinding, options...).Create(t.Context(), request)
	_, reuseErr := adapter.NewClient(New(options...)).Execute(t.Context(), e)

	require.ErrorIs(t, createErr, prompty.ErrCacheResourceScope)
	require.ErrorIs(t, reuseErr, prompty.ErrCacheResourceScope)
	require.Zero(t, calls.Load())
}
