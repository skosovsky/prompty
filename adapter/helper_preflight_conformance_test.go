package adapter

import (
	"context"
	"slices"
	"testing"

	"github.com/skosovsky/prompty/localtools"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

// This wrapper intentionally exposes only Invoker, not descriptor/SDK ports.
type forwardingInvoker struct{ prompty.Invoker }

type helperOutput struct {
	Value int `json:"value"`
}

func TestHighLevelHelpersRetainCheckedPreflightThroughCustomWrapper(t *testing.T) {
	t.Parallel()
	for _, helper := range []struct {
		name string
		run  func(context.Context, prompty.Invoker, *prompty.PromptExecution) error
	}{
		{"structured sync", func(ctx context.Context, invoker prompty.Invoker, exec *prompty.PromptExecution) error {
			_, err := prompty.ExecuteWithStructuredOutput[helperOutput](ctx, invoker, exec)
			return err
		}},
		{"typed tools", func(ctx context.Context, invoker prompty.Invoker, exec *prompty.PromptExecution) error {
			_, err := localtools.ExecuteWithTypedTools(ctx, invoker, exec, localtools.NewTypedToolRegistry())
			return err
		}},
		{"tool validation", func(ctx context.Context, invoker prompty.Invoker, exec *prompty.PromptExecution) error {
			_, err := localtools.ExecuteWithTypedTools(ctx, invoker, exec, localtools.NewTypedToolRegistry())
			return err
		}},
		{"structured native", func(ctx context.Context, invoker prompty.Invoker, exec *prompty.PromptExecution) error {
			for _, err := range prompty.StreamStructuredOutput[helperOutput](ctx, invoker, exec, prompty.StreamNative) {
				return err
			}
			return nil
		}},
		{"structured buffered", func(ctx context.Context, invoker prompty.Invoker, exec *prompty.PromptExecution) error {
			for _, err := range prompty.StreamStructuredOutput[helperOutput](ctx, invoker, exec, prompty.StreamBuffered) {
				return err
			}
			return nil
		}},
	} {
		for _, runtime := range []bool{false, true} {
			for _, rejection := range []struct {
				name   string
				mutate func(*prompty.PromptExecution)
				want   error
			}{
				{"unknown capability", func(exec *prompty.PromptExecution) {
					exec.Requirements.Capabilities = []string{"host.extension.required"}
				}, ErrUnknownProfile},
				{"unsupported output MIME", func(exec *prompty.PromptExecution) {
					exec.Requirements.OutputMIME = []string{"audio/wav"}
				}, ErrUnsupportedCapability},
				{"unknown required cache", func(exec *prompty.PromptExecution) {
					exec.Messages[0].CachePolicy = &prompty.CachePolicy{
						Mechanism: prompty.CacheBlockMarker, Mode: prompty.CacheRequired,
					}
				}, prompty.ErrCacheRequirement},
			} {
				t.Run(helper.name+"/"+rejection.name+runtimeFixtureSuffix(runtime), func(t *testing.T) {
					t.Parallel()
					// Arrange: both checked client variants sit behind a minimal custom port.
					fixture := &checkedFixture{descriptor: fixtureDescriptor()}
					invoker := NewClient(nativeCheckedFixture{fixture})
					if runtime {
						invoker = NewRuntimeClient(nativeCheckedFixture{fixture})
					}
					exec := prompty.SimplePrompt("fixture")
					rejection.mutate(exec)
					before, err := prompty.MarshalExecution(exec, prompty.WirePolicy{State: prompty.StatePreserve})
					require.NoError(t, err)
					// Act.
					err = helper.run(context.Background(), forwardingInvoker{invoker}, exec)
					// Assert: helper preparation never clears guarantees or dispatches a fallback.
					require.ErrorIs(t, err, rejection.want)
					require.Zero(t, fixture.translations)
					require.Zero(t, fixture.calls)
					after, err := prompty.MarshalExecution(exec, prompty.WirePolicy{State: prompty.StatePreserve})
					require.NoError(t, err)
					require.Equal(t, before, after)
				})
			}
		}
	}
}

func runtimeFixtureSuffix(runtime bool) string {
	if runtime {
		return "/runtime"
	}
	return "/client"
}

type defaultOptionsFixture struct{ *checkedFixture }

func (*defaultOptionsFixture) SupportsToolNameCorrelation() bool { return true }

func (f *defaultOptionsFixture) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	f.calls++
	result := prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{Name: "lookup", Args: "{}"}})
	result.Outcome = prompty.OutcomeToolCalls
	return result, nil
}

func TestNameCorrelationUsesEffectiveModelOptions(t *testing.T) {
	t.Parallel()
	// Arrange
	desc := fixtureDescriptor()
	desc.DefaultMaxTokens = 64
	profile := &desc.Profiles[0]
	profile.Capabilities[prompty.CapabilityToolNameCorrelation] = prompty.CapabilitySupported
	profile.ModelOptionsSchema = prompty.JSONDocument(
		`{"type":"object","required":["max_tokens"],"properties":{"max_tokens":{"const":64}}}`,
	)
	fixture := &defaultOptionsFixture{&checkedFixture{descriptor: desc}}
	calls := 0
	registry := localtools.NewTypedToolRegistry()
	fn, err := localtools.NewTypedTool(
		"lookup",
		func(context.Context, struct{}) (int, error) { calls++; return calls, nil },
	)
	require.NoError(t, err)
	require.NoError(t, localtools.RegisterTool(registry, fn))
	exec := prompty.SimplePrompt("fixture")
	exec.Tools = registry.Definitions()
	exec.Requirements.Capabilities = []string{prompty.CapabilityToolNameCorrelation}
	exec.Requirements.Override = profile
	// Act
	history, err := localtools.ExecuteWithTypedTools(t.Context(), NewClient(fixture), exec, registry)
	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, fixture.calls)
	require.Equal(t, 1, calls)
	require.Len(t, history.Messages, 3)
}

func TestNameCorrelationOverlappingChecks(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"model_options", "output_mime:text/plain", "input_mime:image/jpeg"} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			// Arrange
			desc := fixtureDescriptor()
			profile := &desc.Profiles[0]
			profile.Capabilities[prompty.CapabilityToolNameCorrelation] = prompty.CapabilitySupported
			profile.Capabilities[key] = prompty.CapabilitySupported
			registry := localtools.NewTypedToolRegistry()
			called := 0
			tool, err := localtools.NewTypedTool(
				"lookup",
				func(context.Context, struct{}) (int, error) { called++; return called, nil },
			)
			require.NoError(t, err)
			require.NoError(t, localtools.RegisterTool(registry, tool))
			exec := prompty.SimplePrompt("fixture")
			exec.Tools = registry.Definitions()
			exec.Requirements.Capabilities = []string{prompty.CapabilityToolNameCorrelation, key}
			exec.Requirements.Override = profile
			switch key {
			case "model_options":
				profile.ModelOptionsSchema = prompty.JSONDocument(`{"type":"object"}`)
			case "output_mime:text/plain":
				profile.OutputMIME = []string{"text/plain"}
				exec.Requirements.OutputMIME = []string{"text/plain"}
			case "input_mime:image/jpeg":
				profile.InputMIME = []string{"image/jpeg"}
				exec.Messages[0].Content = []prompty.ContentPart{
					prompty.MediaPart{MediaType: "image", MIMEType: "image/jpeg", Data: []byte{1}},
				}
			}
			fixture := &defaultOptionsFixture{&checkedFixture{descriptor: desc}}
			report, err := Preflight(desc, exec, "", false)
			require.NoError(t, err)
			partial := prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{Name: "lookup", Args: "{}"}})
			partial.Diagnostics = report
			for i, check := range report.Checks {
				if check.Requirement == key {
					partial.Diagnostics.Checks = slices.Delete(slices.Clone(report.Checks), i, i+1)
					break
				}
			}
			// Act
			resolved := *exec
			resolved.Requirements.Override = nil
			complete := *partial
			complete.Diagnostics = report
			admitted, resolvedErr := prompty.AdmitToolCalls(t.Context(), &resolved, &complete, registry)
			blocked, missing := prompty.AdmitToolCalls(t.Context(), exec, partial, registry)
			history, err := localtools.ExecuteWithTypedTools(t.Context(), NewClient(fixture), exec, registry)
			// Assert
			require.NoError(t, resolvedErr)
			require.Len(t, admitted, 1)
			require.ErrorIs(t, missing, prompty.ErrToolScope)
			require.Nil(t, blocked)
			require.NoError(t, err)
			require.NotNil(t, history)
			require.Equal(t, 1, called)
			require.Equal(t, 1, fixture.calls)
		})
	}
}

func TestInferredConstraintsAreNotCapabilities(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"model_options", "output_mime:application/json"} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			// Arrange
			desc := fixtureDescriptor()
			desc.StructuredOutputMIME = "application/json"
			profile := &desc.Profiles[0]
			profile.OutputMIME = []string{desc.StructuredOutputMIME}
			profile.ModelOptionsSchema = prompty.JSONDocument("true")
			profile.Capabilities[prompty.CapabilityToolNameCorrelation] = prompty.CapabilitySupported
			profile.Capabilities[key] = prompty.CapabilitySupported
			profile.ForbiddenCombinations = [][]string{{prompty.CapabilityTools, key}}
			registry := localtools.NewTypedToolRegistry()
			called := 0
			tool, err := localtools.NewTypedTool(
				"lookup",
				func(context.Context, struct{}) (int, error) { called++; return called, nil },
			)
			require.NoError(t, err)
			require.NoError(t, localtools.RegisterTool(registry, tool))
			exec := prompty.SimplePrompt("fixture")
			exec.Tools = registry.Definitions()
			exec.Requirements.Capabilities = []string{prompty.CapabilityToolNameCorrelation}
			exec.Requirements.Override = profile
			exec.ResponseFormat = &prompty.SchemaDefinition{
				Name:   "obj",
				Schema: prompty.JSONDocument(`{"type":"object"}`),
			}
			fixture := &defaultOptionsFixture{&checkedFixture{descriptor: desc}}
			resp := prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{Name: "lookup", Args: "{}"}})
			resp.Diagnostics, err = Preflight(desc, exec, "", false)
			require.NoError(t, err)
			extra := *exec
			extra.Requirements.Override = nil
			extra.Requirements.Capabilities = []string{prompty.CapabilityToolNameCorrelation, key}
			// Act
			history, runErr := localtools.ExecuteWithTypedTools(t.Context(), NewClient(fixture), exec, registry)
			calls, admitErr := prompty.AdmitToolCalls(t.Context(), &extra, resp, registry)
			// Assert
			require.NoError(t, runErr)
			require.NotNil(t, history)
			require.Equal(t, 1, called)
			require.Equal(t, 1, fixture.calls)
			require.ErrorIs(t, admitErr, prompty.ErrToolScope)
			require.Nil(t, calls)
		})
	}
}
