package anthropic

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	// Ignore HTTP/2 client readLoop goroutine left by default client after FetchImage (e.g. TestTranslate_ImagePartURLFetchFails).
	goleak.VerifyTestMain(m, goleak.IgnoreTopFunction("internal/poll.runtime_pollWait"))
}

func ExampleAdapter_Translate() {
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:    prompty.RoleUser,
				Content: []prompty.ContentPart{prompty.TextPart{Text: "Hello"}},
			},
		},
	}
	params, _ := a.Translate(exec)
	fmt.Println(params.Messages[0].OfUser.Content[0].OfText.Text)
	// Output: Hello
}

func TestTranslate_TextOnly(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:    prompty.RoleUser,
				Content: []prompty.ContentPart{prompty.TextPart{Text: "Hello"}},
			},
		},
	}
	before := exec.Clone()
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	assert.NotNil(t, params.Messages[0].OfUser.Content[0].OfText)
	assert.Equal(t, "Hello", params.Messages[0].OfUser.Content[0].OfText.Text)
	assert.Equal(t, defaultMaxTokens, params.MaxTokens)
	assert.Equal(t, before.Messages, exec.Messages)
}

func TestTranslate_DoesNotMutatePromptExecution(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleSystem, Content: []prompty.ContentPart{prompty.TextPart{Text: "A"}}},
			{Role: prompty.RoleSystem, Content: []prompty.ContentPart{prompty.TextPart{Text: "B"}}},
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
	}
	before := exec.Clone()
	_, err := a.Translate(exec)
	require.NoError(t, err)
	assert.Equal(t, before.Messages, exec.Messages)
}

func TestTranslate_SystemMessage(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:    prompty.RoleSystem,
				Content: []prompty.ContentPart{prompty.TextPart{Text: "You are a helper."}},
			},
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.System, 1)
	assert.Equal(t, "You are a helper.", params.System[0].Text)
	require.Len(t, params.Messages, 1)
}

func TestTranslate_ToolResult(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleTool, Content: []prompty.ContentPart{
				prompty.ToolResultPart{
					ToolCallID: "call_1",
					Name:       "get_weather",
					Content:    []prompty.ContentPart{prompty.TextPart{Text: "Sunny"}},
					IsError:    false,
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.NotNil(t, params.Messages[0].OfUser)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	assert.NotNil(t, params.Messages[0].OfUser.Content[0].OfToolResult)
	assert.Equal(t, "call_1", params.Messages[0].OfUser.Content[0].OfToolResult.ToolUseID)
}

func TestTranslate_BatchedToolResults(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleTool, Content: []prompty.ContentPart{
				prompty.ToolResultPart{
					ToolCallID: "call_1",
					Name:       "get_weather",
					Content:    []prompty.ContentPart{prompty.TextPart{Text: "Sunny"}},
					IsError:    false,
				},
				prompty.ToolResultPart{
					ToolCallID: "call_2",
					Name:       "get_time",
					Content:    []prompty.ContentPart{prompty.TextPart{Text: "12:00"}},
					IsError:    true,
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.NotNil(t, params.Messages[0].OfUser)
	require.Len(t, params.Messages[0].OfUser.Content, 2)
	require.NotNil(t, params.Messages[0].OfUser.Content[0].OfToolResult)
	require.NotNil(t, params.Messages[0].OfUser.Content[1].OfToolResult)
	assert.Equal(t, "call_1", params.Messages[0].OfUser.Content[0].OfToolResult.ToolUseID)
	assert.Equal(t, "call_2", params.Messages[0].OfUser.Content[1].OfToolResult.ToolUseID)
	data, err := json.Marshal(params.Messages[0])
	require.NoError(t, err)
	require.Contains(t, string(data), `"is_error":true`)
	require.True(t, params.Messages[0].OfUser.Content[1].OfToolResult.IsError.Value)
	require.False(t, params.Messages[0].OfUser.Content[0].OfToolResult.IsError.Value)
}

func TestTranslate_ToolResult_WithMediaPart_PassThrough(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleTool, Content: []prompty.ContentPart{
				prompty.ToolResultPart{
					ToolCallID: "call_1",
					Name:       "screenshot",
					Content: []prompty.ContentPart{
						prompty.TextPart{Text: "Chart"},
						prompty.MediaPart{
							MediaType: "image",
							MIMEType:  "image/png",
							Data:      []byte{0x89, 0x50, 0x4e, 0x47},
						},
					},
					IsError: false,
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	toolResult := params.Messages[0].OfUser.Content[0].OfToolResult
	require.NotNil(t, toolResult)
	require.Len(t, toolResult.Content, 2)
	assert.NotNil(t, toolResult.Content[0].OfText)
	assert.NotNil(t, toolResult.Content[1].OfImage)
}

func TestTranslate_CacheControlOnMessage(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:        prompty.RoleSystem,
				Content:     []prompty.ContentPart{prompty.TextPart{Text: "You are a helper."}},
				CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheBlockMarker},
			},
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.System, 1)
	assert.Equal(t, "You are a helper.", params.System[0].Text)
	// CachePolicy on message must set cache control on system block.
	assert.Equal(t, "ephemeral", string(params.System[0].CacheControl.Type))
	require.Len(t, params.Messages, 1)
}

func TestTranslate_ModelOptions(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{
			MaxTokens: new(int64(500)),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	assert.Equal(t, int64(500), params.MaxTokens)
}

func TestTranslate_ProviderSettingsMapping(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{
			ProviderSettings: prompty.MustJSONDocumentFromMap(map[string]any{

				"stop_sequences": []any{"STOP", "END"},
			}),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	assert.Equal(t, []string{"STOP", "END"}, params.StopSequences)
}

func TestTranslate_ProviderSettingsMapping_RejectsInvalidValues(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{
			ProviderSettings: prompty.MustJSONDocumentFromMap(map[string]any{
				"top_k":          "bad",
				"stop_sequences": []any{"STOP"},
			}),
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrInvalidProviderSettings)
}

func TestTranslate_ProviderSettingsMapping_RejectsUnknownKey(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{
			ProviderSettings: prompty.MustJSONDocumentFromMap(map[string]any{

				"extra_anthropic": true,
			}),
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrInvalidProviderSettings)
}

func TestTranslate_NilExecution(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	_, err := a.Translate(nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrNilExecution)
}

func TestTranslate_WithTools(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:    prompty.RoleUser,
				Content: []prompty.ContentPart{prompty.TextPart{Text: "Call get_weather"}},
			},
		},
		Tools: []prompty.ToolDefinition{
			{
				Name:        "get_weather",
				Description: "Get weather for a location",
				Parameters: prompty.MustJSONDocumentFromMap(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"location": map[string]any{"type": "string"},
					},
					"required": []any{"location"},
				}),
			},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Tools, 1)
	tool := params.Tools[0].OfTool
	require.NotNil(t, tool)
	assert.Equal(t, "get_weather", tool.Name)
	assert.Equal(t, "Get weather for a location", tool.Description.Value)
	assert.Len(t, tool.InputSchema.Required, 1)
	assert.Equal(t, "location", tool.InputSchema.Required[0])
}

func TestTranslate_WithForcedToolChoice(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:    prompty.RoleUser,
				Content: []prompty.ContentPart{prompty.TextPart{Text: "Call tool"}},
			},
		},
		Tools: []prompty.ToolDefinition{
			{Name: "get_weather", Parameters: prompty.MustJSONDocumentFromMap(map[string]any{"type": "object"})},
		},
		ForcedTool: "get_weather",
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.NotNil(t, params.ToolChoice.OfTool)
	assert.Equal(t, "get_weather", params.ToolChoice.OfTool.Name)
}

func TestTranslate_ForcedToolNotDeclared_ReturnsError(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	_, err := a.Translate(&prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:    prompty.RoleUser,
				Content: []prompty.ContentPart{prompty.TextPart{Text: "Call tool"}},
			},
		},
		Tools:      []prompty.ToolDefinition{{Name: "other_tool"}},
		ForcedTool: "missing_tool",
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrForcedToolNotFound)
}

func TestToolSchemaFromParameters_RequiredAsStringSlice(t *testing.T) {
	t.Parallel()
	// When building ToolDefinition in Go, required is often []string; it must not be dropped.
	params := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"q":     map[string]any{"type": "string"},
			"limit": map[string]any{"type": "integer"},
		},
		"required": []string{"q", "limit"},
	}
	schema := toolSchemaFromParameters(params)
	require.Len(t, schema.Required, 2)
	assert.Equal(t, "q", schema.Required[0])
	assert.Equal(t, "limit", schema.Required[1])
}

func TestTranslate_ImagePartData(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{
					MediaType: "image",
					Data:      []byte{0xff, 0xd8},
					MIMEType:  "image/jpeg",
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	assert.NotNil(t, params.Messages[0].OfUser.Content[0].OfImage)
}

func TestTranslate_ImagePartURLWithoutData(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{
					MediaType: "image",
					URL:       "https://example.com/img.png",
					MIMEType:  "image/png",
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	img := params.Messages[0].OfUser.Content[0].OfImage
	require.NotNil(t, img)
	sourceType := img.Source.GetType()
	require.NotNil(t, sourceType)
	assert.Equal(t, "url", *sourceType)
	url := img.Source.GetURL()
	require.NotNil(t, url)
	assert.Equal(t, "https://example.com/img.png", *url)
}

func TestTranslate_ImagePartDataTakesPrecedenceOverURL(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{
					MediaType: "image",
					Data:      []byte{0xff, 0xd8},
					URL:       "https://example.com/img.png",
					MIMEType:  "image/jpeg",
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	assert.NotNil(t, params.Messages[0].OfUser.Content[0].OfImage)
}

func TestTranslate_PDFPartData(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{
					MediaType: "document",
					Data:      []byte("%PDF-1.7"),
					MIMEType:  "application/pdf",
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	doc := params.Messages[0].OfUser.Content[0].OfDocument
	require.NotNil(t, doc)
	mediaType := doc.Source.GetMediaType()
	require.NotNil(t, mediaType)
	assert.Equal(t, "application/pdf", *mediaType)
	sourceType := doc.Source.GetType()
	require.NotNil(t, sourceType)
	assert.Equal(t, "base64", *sourceType)
	data := doc.Source.GetData()
	require.NotNil(t, data)
	assert.NotEmpty(t, *data)
}

func TestTranslate_PDFPartData_WithMessageCacheControlSetsCacheControl(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:        prompty.RoleUser,
				CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheBlockMarker},
				Content: []prompty.ContentPart{
					prompty.MediaPart{
						MediaType: "document",
						Data:      []byte("%PDF-1.7"),
						MIMEType:  "application/pdf",
					},
				},
			},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	doc := params.Messages[0].OfUser.Content[0].OfDocument
	require.NotNil(t, doc)
	require.NotNil(t, doc.CacheControl)
	assert.Equal(t, "ephemeral", string(doc.CacheControl.Type))
}

func TestTranslate_PDFPartData_WithPartCacheControlOverridesMessage(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:        prompty.RoleUser,
				CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheImplicitPrefix},
				Content: []prompty.ContentPart{
					prompty.MediaPart{
						MediaType:   "document",
						Data:        []byte("%PDF-1.7"),
						MIMEType:    "application/pdf",
						CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheBlockMarker},
					},
				},
			},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	doc := params.Messages[0].OfUser.Content[0].OfDocument
	require.NotNil(t, doc)
	require.NotNil(t, doc.CacheControl)
	assert.Equal(t, "ephemeral", string(doc.CacheControl.Type))
}

func TestTranslate_PDFPartURLWithoutData(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{
					MediaType: "document",
					URL:       "https://example.com/file.pdf",
					MIMEType:  "application/pdf",
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	doc := params.Messages[0].OfUser.Content[0].OfDocument
	require.NotNil(t, doc)
	sourceType := doc.Source.GetType()
	require.NotNil(t, sourceType)
	assert.Equal(t, "url", *sourceType)
	url := doc.Source.GetURL()
	require.NotNil(t, url)
	assert.Equal(t, "https://example.com/file.pdf", *url)
}

func TestTranslate_DocumentPartTextPlainPassThrough(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{
					MediaType: "document",
					Data:      []byte("plain text"),
					MIMEType:  "text/plain",
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfUser.Content, 1)
	doc := params.Messages[0].OfUser.Content[0].OfDocument
	require.NotNil(t, doc)
	mediaType := doc.Source.GetMediaType()
	require.NotNil(t, mediaType)
	assert.Equal(t, "text/plain", *mediaType)
}

func TestTranslate_DocumentPartUnsupportedMIMERejected(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{
					MediaType: "document",
					Data:      []byte(`{"x":1}`),
					MIMEType:  "application/json",
				},
			}},
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	require.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
	assert.Contains(t, err.Error(), `unsupported media MIME "application/json"`)
}

func TestTranslate_MediaPartDataWithoutMIMETypeRejected(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{MediaType: "image", Data: []byte{0xff, 0xd8}},
			}},
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	require.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
	assert.Contains(t, err.Error(), "MediaPart.MIMEType is required")
}

func TestTranslate_MediaPartURLWithoutMIMETypeRejected(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{MediaType: "document", URL: "https://example.com/file.pdf"},
			}},
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	require.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
	assert.Contains(t, err.Error(), "MediaPart.MIMEType is required")
}

func TestTranslate_RequiredUnmappedCacheControl_ReturnsError(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:        prompty.RoleUser,
				CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheImplicitPrefix, Mode: prompty.CacheRequired},
				Content: []prompty.ContentPart{
					prompty.TextPart{Text: "Hello"},
				},
			},
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	require.ErrorIs(t, err, prompty.ErrCacheRequirement)
}

func TestTranslate_AssistantToolCalls(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleAssistant, Content: []prompty.ContentPart{
				prompty.TextPart{Text: "Calling tool."},
				prompty.ToolCallPart{ID: "call_1", Name: "get_weather", Args: `{"location":"NYC"}`},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.Len(t, params.Messages[0].OfAssistant.Content, 2)
	assert.NotNil(t, params.Messages[0].OfAssistant.Content[0].OfText)
	assert.NotNil(t, params.Messages[0].OfAssistant.Content[1].OfToolUse)
	assert.Equal(t, "call_1", params.Messages[0].OfAssistant.Content[1].OfToolUse.ID)
	assert.Equal(t, "get_weather", params.Messages[0].OfAssistant.Content[1].OfToolUse.Name)
}

func TestTranslate_AssistantToolCall_RejectsArgsChunkWithoutGlue(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleAssistant, Content: []prompty.ContentPart{
				prompty.ToolCallPart{ID: "call_1", Name: "get_weather", ArgsChunk: `{"location":"NYC"}`},
			}},
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	assert.ErrorIs(t, err, prompty.ErrIncompleteToolCallArgs)
}

func TestTranslate_UnsupportedRole(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: "unknown_role", Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrUnsupportedRole)
}

func TestTranslate_StopSequences(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{Stop: []string{"STOP", "END"}},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	assert.Equal(t, []string{"STOP", "END"}, params.StopSequences)
}

func TestParseResponse_TextOnly(t *testing.T) {
	t.Parallel()
	a := New()
	msg := &anthropic.Message{
		Content: []anthropic.ContentBlockUnion{{Type: "text", Text: "Hello back"}},
	}
	resp, err := a.ParseResponse(msg)
	require.NoError(t, err)
	require.Len(t, resp.Content, 1)
	assert.Equal(t, "Hello back", resp.Content[0].(prompty.TextPart).Text)
}

func TestParseResponse_UsageBreakdown(t *testing.T) {
	t.Parallel()
	a := New()
	msg := &anthropic.Message{
		Content: []anthropic.ContentBlockUnion{{Type: "text", Text: "Hello back"}},
		Usage: anthropic.Usage{
			InputTokens:              12,
			OutputTokens:             5,
			CacheReadInputTokens:     7,
			CacheCreationInputTokens: 3,
		},
	}
	resp, err := a.ParseResponse(msg)
	require.NoError(t, err)
	assert.Equal(t, prompty.Usage{
		PromptTokens:              22,
		CompletionTokens:          5,
		TotalTokens:               27,
		PromptTokensCached:        7,
		PromptTokensCacheCreation: 3,
		Known: []prompty.UsageCounter{
			prompty.UsagePrompt, prompty.UsageCompletion, prompty.UsageTotal,
			prompty.UsageCacheRead, prompty.UsageCacheWrite,
		},
		Mode: prompty.UsageCumulative,
	}, resp.Usage)
}

func TestParseResponse_FinishReason(t *testing.T) {
	t.Parallel()
	a := New()
	msg := &anthropic.Message{
		Content:    []anthropic.ContentBlockUnion{{Type: "text", Text: "done"}},
		StopReason: anthropic.StopReasonEndTurn,
	}
	resp, err := a.ParseResponse(msg)
	require.NoError(t, err)
	assert.Equal(t, "end_turn", resp.FinishReason)
}

func TestParseResponse_NilMessage(t *testing.T) {
	t.Parallel()
	a := New()
	_, err := a.ParseResponse(nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrInvalidResponse)
}

func TestParseResponse_ToolCalls(t *testing.T) {
	t.Parallel()
	a := New()
	toolInput, _ := json.Marshal(map[string]any{"location": "NYC"})
	msg := &anthropic.Message{
		Content: []anthropic.ContentBlockUnion{{
			Type:  "tool_use",
			ID:    "call_1",
			Name:  "get_weather",
			Input: json.RawMessage(toolInput),
		}},
	}
	resp, err := a.ParseResponse(msg)
	require.NoError(t, err)
	require.Len(t, resp.Content, 1)
	tc := resp.Content[0].(prompty.ToolCallPart)
	assert.Equal(t, "call_1", tc.ID)
	assert.Equal(t, "get_weather", tc.Name)
	assert.Contains(t, tc.Args, "NYC")
}

func TestParseResponse_OutputFormatToolUse_RemainsToolCall(t *testing.T) {
	t.Parallel()
	a := New()
	structuredJSON := `{"name":"Alice","age":30}`
	msg := &anthropic.Message{
		Content: []anthropic.ContentBlockUnion{{
			Type:  "tool_use",
			ID:    "call_out",
			Name:  "output_format",
			Input: json.RawMessage(structuredJSON),
		}},
	}
	resp, err := a.ParseResponse(msg)
	require.NoError(t, err)
	require.Len(t, resp.Content, 1)
	tc, ok := resp.Content[0].(prompty.ToolCallPart)
	require.True(t, ok)
	assert.Equal(t, "output_format", tc.Name)
	assert.Equal(t, "call_out", tc.ID)
	assert.JSONEq(t, structuredJSON, tc.Args)
}

func TestParseResponse_EmptyContent(t *testing.T) {
	t.Parallel()
	a := New()
	msg := &anthropic.Message{Content: []anthropic.ContentBlockUnion{}}
	_, err := a.ParseResponse(msg)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrEmptyResponse)
}

func TestParseResponse_EmptyToolUseArgsFailsClosed(t *testing.T) {
	t.Parallel()
	a := New()
	msg := &anthropic.Message{
		Content: []anthropic.ContentBlockUnion{{
			Type:  "tool_use",
			ID:    "call_1",
			Name:  "get_weather",
			Input: json.RawMessage(""),
		}},
	}
	_, err := a.ParseResponse(msg)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrMalformedArgs)
}

func TestParseResponse_EmptyBlockTypeFailsClosed(t *testing.T) {
	t.Parallel()
	a := New()
	msg := &anthropic.Message{
		Content: []anthropic.ContentBlockUnion{
			{Type: ""},
		},
	}
	_, err := a.ParseResponse(msg)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
}

func TestParseResponse_UnknownBlockTypeFailsClosed(t *testing.T) {
	t.Parallel()
	a := New()
	msg := &anthropic.Message{
		Content: []anthropic.ContentBlockUnion{
			{Type: "future_unknown_block"},
		},
	}
	_, err := a.ParseResponse(msg)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
}

func TestUsageFromAnthropic_MapsBreakdownFields(t *testing.T) {
	t.Parallel()

	got, err := usageFromAnthropic(anthropic.Usage{
		InputTokens:              40,
		OutputTokens:             9,
		CacheReadInputTokens:     11,
		CacheCreationInputTokens: 6,
	})
	require.NoError(t, err)

	assert.Equal(t, prompty.Usage{
		PromptTokens:              57,
		CompletionTokens:          9,
		TotalTokens:               66,
		PromptTokensCached:        11,
		PromptTokensCacheCreation: 6,
		Known: []prompty.UsageCounter{
			prompty.UsagePrompt, prompty.UsageCompletion, prompty.UsageTotal,
			prompty.UsageCacheRead, prompty.UsageCacheWrite,
		},
		Mode: prompty.UsageCumulative,
	}, got)
}

func TestTranslate_InvalidToolCallArgs(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleAssistant, Content: []prompty.ContentPart{
				prompty.ToolCallPart{ID: "call_1", Name: "fn", Args: "not valid json"},
			}},
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrMalformedArgs)
}

func TestTranslate_ToolsWithResponseFormat_NativeFieldsCoexist(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		Tools: []prompty.ToolDefinition{
			{
				Name:        "my_tool",
				Description: "A tool",
				Parameters:  prompty.MustJSONDocumentFromMap(map[string]any{"type": "object"}),
			},
		},
		ResponseFormat: &prompty.SchemaDefinition{
			Schema: prompty.MustJSONDocumentFromMap(map[string]any{
				"type":       "object",
				"properties": map[string]any{"x": map[string]any{"type": "string"}},
			}),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Tools, 1)
	assert.Equal(t, "my_tool", params.Tools[0].OfTool.Name)
	assert.Equal(t, "object", params.OutputConfig.Format.Schema["type"])
	assert.Nil(t, params.ToolChoice.OfTool)
}

func TestTranslate_ResponseFormat_UsesNativeOutputConfig(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ResponseFormat: &prompty.SchemaDefinition{
			Name: "my_schema",
			Schema: prompty.MustJSONDocumentFromMap(map[string]any{
				"type":       "object",
				"properties": map[string]any{"x": map[string]any{"type": "string"}},
				"required":   []any{"x"},
			}),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.NotNil(t, params)
	assert.Empty(t, params.Tools)
	assert.Nil(t, params.ToolChoice.OfTool)
	assert.Equal(t, []any{"x"}, params.OutputConfig.Format.Schema["required"])
	wire, marshalErr := json.Marshal(params)
	require.NoError(t, marshalErr)
	var request map[string]any
	require.NoError(t, json.Unmarshal(wire, &request))
	format := request["output_config"].(map[string]any)["format"].(map[string]any)
	assert.Equal(t, "json_schema", format["type"])
	assert.NotContains(t, request, "tools")
	assert.NotContains(t, request, "tool_choice")
}

func TestTranslate_ResponseFormat_PassesFullSchemaWithAdditionalProperties(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ResponseFormat: &prompty.SchemaDefinition{
			Schema: prompty.MustJSONDocumentFromMap(map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"x": map[string]any{"type": "string"}},
				"required":             []any{"x"},
				"additionalProperties": false,
				"description":          "Strict output schema",
			}),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	assert.Empty(t, params.Tools)
	schema := params.OutputConfig.Format.Schema
	assert.NotNil(t, schema["properties"])
	assert.Equal(t, []any{"x"}, schema["required"])
	assert.Equal(t, false, schema["additionalProperties"])
	assert.Equal(t, "Strict output schema", schema["description"])
}
func TestMessagesRejectsRemovedSamplingOptions(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"temperature", "top_p", "top_k"} {
		// Arrange
		provider := New(WithModel("fixture"))
		exec := prompty.SimplePrompt("fixture")
		exec.ModelOptions = new(prompty.ModelOptions)
		switch key {
		case "temperature":
			exec.ModelOptions.Temperature = new(0.3)
		case "top_p":
			exec.ModelOptions.TopP = new(0.8)
		case "top_k":
			exec.ModelOptions.ProviderSettings = prompty.MustJSONDocumentFromMap(map[string]any{key: 3})
		}
		// Act
		_, err := provider.Translate(exec)
		// Assert
		require.ErrorIs(t, err, adapter.ErrInvalidProviderSettings)
	}
}
