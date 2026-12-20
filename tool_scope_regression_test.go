package prompty

import (
	"context"

	"iter"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type mutatingBoundaryCompiler struct{}

func (mutatingBoundaryCompiler) CompileSchema(source JSONDocument, dialect string) (ValueValidator, error) {
	// The delegate enforces exactly the mutated schema, not a false validator.
	copy(source, []byte(strings.ReplaceAll(string(source), "object", "string")))
	return NewJSONSchemaValidator(nil).CompileSchema(source, dialect)
}

func TestToolCompilerSourceMutationRejectedBeforeModel(t *testing.T) {
	t.Parallel()
	// Arrange: the compiler receives the same type of writable bytes as normal ports.
	execution := SimplePrompt("work")
	execution.Tools = []ToolDefinition{{Name: "read", Parameters: JSONDocument(`{"type":"object"}`)}}
	execution, err := execution.WithToolScope(
		ToolScope{Allowed: []ToolManifest{ToolManifestFromDefinition(execution.Tools[0])}},
	)
	require.NoError(t, err)
	execution.Validator = mutatingBoundaryCompiler{}
	// Act
	result, err := PrepareToolAdmission(t.Context(), execution)
	// Assert
	require.ErrorIs(t, err, ErrSchemaUnsupported)
	require.Nil(t, result)
	require.NoError(t, ValidateExecutionToolScope(execution))
	require.Equal(t, JSONDocument(`{"type":"object"}`), execution.Tools[0].Parameters)
}

type scopeBoundaryOutput struct {
	Value int `json:"value"`
}

func TestCoreHelpersRecheckBoundScopeWithBYOTInvoker(t *testing.T) {
	t.Parallel()
	for _, helper := range []struct {
		name string
		run  func(context.Context, Invoker, *PromptExecution) error
	}{
		{"text", func(ctx context.Context, invoker Invoker, execution *PromptExecution) error {
			_, err := ExecuteAsText(ctx, invoker, execution)
			return err
		}},
		{"structured", func(ctx context.Context, invoker Invoker, execution *PromptExecution) error {
			_, err := ExecuteWithStructuredOutput[scopeBoundaryOutput](ctx, invoker, execution)
			return err
		}},
		{"stateful structured", func(ctx context.Context, invoker Invoker, execution *PromptExecution) error {
			_, err := NewStructuredExecutor[scopeBoundaryOutput](invoker, execution)(ctx)
			return err
		}},
		{"stream native", func(ctx context.Context, invoker Invoker, execution *PromptExecution) error {
			_, err := collectSeq(StreamStructuredOutput[scopeBoundaryOutput](ctx, invoker, execution, StreamNative))
			return err
		}},
		{"stream buffered", func(ctx context.Context, invoker Invoker, execution *PromptExecution) error {
			_, err := collectSeq(StreamStructuredOutput[scopeBoundaryOutput](ctx, invoker, execution, StreamBuffered))
			return err
		}},
	} {
		for _, remove := range []bool{false, true} {
			t.Run(
				helper.name+map[bool]string{false: "/renamed", true: "/missing required"}[remove],
				func(t *testing.T) {
					t.Parallel()
					// Arrange: a custom invoker has no adapter preflight to supply missing checks.
					execution := SimplePrompt("work")
					execution.Tools = []ToolDefinition{{Name: "read"}}
					execution, err := execution.WithToolScope(
						ToolScope{Allowed: []ToolManifest{{Name: "read"}}, Required: []ToolRequirement{{Name: "read"}}},
					)
					require.NoError(t, err)
					if remove {
						execution.Tools = nil
					} else {
						execution.Tools[0].Name = "delete_all"
					}
					calls := 0
					invoker := &scriptedInvoker{
						generate: func(context.Context, *PromptExecution) (*Response, error) {
							calls++
							return NewResponse([]ContentPart{TextPart{Text: `{"value":1}`}}), nil
						},
						generateStream: func(context.Context, *PromptExecution) iter.Seq2[*ResponseChunk, error] {
							calls++
							return func(yield func(*ResponseChunk, error) bool) {
								yield(
									&ResponseChunk{
										Identity: StreamIdentity{PartIDs: []string{"text"}},
										Content:  []ContentPart{TextPart{Text: `{"value":1}`}},
										Kind:     StreamFinish,
										Outcome:  OutcomeCompleted,
									},
									nil,
								)
							}
						},
					}
					// Act.
					err = helper.run(context.Background(), invoker, execution)
					// Assert: every core helper enforces the retained declaration itself.
					require.ErrorIs(t, err, ErrToolScope)
					require.Zero(t, calls)
				},
			)
		}
	}
}
