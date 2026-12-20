package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/openai/openai-go/v4"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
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
	fmt.Println(params.Messages[0].OfUser.Content.OfString.Value)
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
	assert.NotNil(t, params.Messages[0].OfUser)
	assert.Equal(t, "Hello", params.Messages[0].OfUser.Content.OfString.Value)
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
	require.Len(t, params.Messages, 2)
	assert.NotNil(t, params.Messages[0].OfSystem)
	assert.Equal(t, "You are a helper.", params.Messages[0].OfSystem.Content.OfString.Value)
	assert.NotNil(t, params.Messages[1].OfUser)
}

func TestTranslate_CacheControlIgnored(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:        prompty.RoleSystem,
				CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheBlockMarker},
				Content: []prompty.ContentPart{
					prompty.TextPart{
						Text:        "System",
						CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheBlockMarker},
					},
				},
			},
			{
				Role:        prompty.RoleUser,
				CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheBlockMarker},
				Content: []prompty.ContentPart{
					prompty.TextPart{
						Text:        "Look",
						CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheBlockMarker},
					},
					prompty.MediaPart{
						MediaType:   "image",
						MIMEType:    "image/png",
						Data:        []byte{0x89, 0x50, 0x4e, 0x47},
						CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheBlockMarker},
					},
				},
			},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 2)
	require.NotNil(t, params.Messages[0].OfSystem)
	require.NotNil(t, params.Messages[1].OfUser)
	parts := params.Messages[1].OfUser.Content.OfArrayOfContentParts
	require.Len(t, parts, 2)
	assert.NotNil(t, parts[0].GetText())
	assert.NotNil(t, parts[1].GetImageURL())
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
				Description: "Get weather",
				Parameters:  prompty.MustJSONDocumentFromMap(map[string]any{"type": "object"}),
			},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Tools, 1)
	assert.Equal(t, "get_weather", params.Tools[0].GetFunction().Name)
	assert.Equal(t, "Get weather", params.Tools[0].GetFunction().Description.Value)
}

func TestTranslate_ForcedToolChoice(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "hi"}}},
		},
		Tools: []prompty.ToolDefinition{{
			Name:       "get_weather",
			Parameters: prompty.MustJSONDocumentFromMap(map[string]any{"type": "object"}),
		}},
		ForcedTool: "get_weather",
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.NotNil(t, params)
	fn := params.ToolChoice.GetFunction()
	require.NotNil(t, fn)
	assert.Equal(t, "get_weather", fn.Name)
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
	assert.NotNil(t, params.Messages[0].OfTool)
	assert.Equal(t, "call_1", params.Messages[0].OfTool.ToolCallID)
	assert.Equal(t, "Sunny", params.Messages[0].OfTool.Content.OfString.Value)
}

func TestTranslate_ToolMessage_UnexpectedTextPart_FailFast(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleTool, Content: []prompty.ContentPart{
				prompty.ToolResultPart{
					ToolCallID: "call_1",
					Name:       "get_weather",
					Content:    []prompty.ContentPart{prompty.TextPart{Text: "Sunny"}},
				},
				prompty.TextPart{Text: "ignored noise"},
			}},
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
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
					IsError:    false,
				},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 2)
	require.NotNil(t, params.Messages[0].OfTool)
	require.NotNil(t, params.Messages[1].OfTool)
	assert.Equal(t, "call_1", params.Messages[0].OfTool.ToolCallID)
	assert.Equal(t, "Sunny", params.Messages[0].OfTool.Content.OfString.Value)
	assert.Equal(t, "call_2", params.Messages[1].OfTool.ToolCallID)
	assert.Equal(t, "12:00", params.Messages[1].OfTool.Content.OfString.Value)
}

func TestTranslate_ToolResult_WithMediaPart_FailFast(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleTool, Content: []prompty.ContentPart{
				prompty.ToolResultPart{
					ToolCallID: "call_1",
					Name:       "screenshot",
					Content: []prompty.ContentPart{
						prompty.TextPart{Text: "Here is the chart."},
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
	_, err := a.Translate(exec)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
}

func TestTranslate_ModelOptions(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{
			Temperature: new(0.5),
			MaxTokens:   new(int64(100)),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	assert.True(t, params.Temperature.Valid())
	assert.InDelta(t, 0.5, params.Temperature.Value, 1e-6)
	assert.True(t, params.MaxCompletionTokens.Valid())
	assert.Equal(t, int64(100), params.MaxCompletionTokens.Value)
}

func TestTranslate_ProviderSettingsMapping(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{
			Model:       "o3-mini",
			Temperature: new(0.8),
			MaxTokens:   new(int64(200)),
			ProviderSettings: prompty.MustJSONDocumentFromMap(map[string]any{
				"presence_penalty":  0.2,
				"frequency_penalty": 0.4,
				"seed":              42,
				"logprobs":          true,
				"top_logprobs":      5,
				"reasoning_effort":  "low",
			}),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	assert.True(t, params.PresencePenalty.Valid())
	assert.InDelta(t, 0.2, params.PresencePenalty.Value, 1e-6)
	assert.True(t, params.FrequencyPenalty.Valid())
	assert.InDelta(t, 0.4, params.FrequencyPenalty.Value, 1e-6)
	assert.True(t, params.Seed.Valid())
	assert.Equal(t, int64(42), params.Seed.Value)
	assert.True(t, params.Logprobs.Valid())
	assert.True(t, params.Logprobs.Value)
	assert.True(t, params.TopLogprobs.Valid())
	assert.Equal(t, int64(5), params.TopLogprobs.Value)
	assert.Equal(t, "low", string(params.ReasoningEffort))
	// Raw mapping does not silently remove options; checked profiles gate combinations.
	assert.True(t, params.Temperature.Valid())
	assert.InDelta(t, 0.8, params.Temperature.Value, 0)
	assert.False(t, params.MaxTokens.Valid())
	assert.True(t, params.MaxCompletionTokens.Valid())
	assert.Equal(t, int64(200), params.MaxCompletionTokens.Value)
}

func TestTranslate_ModelNameDoesNotRemoveTemperature(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{
			Model:       "o3-mini",
			Temperature: new(0.7),
			MaxTokens:   new(int64(150)),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	assert.True(t, params.Temperature.Valid())
	assert.InDelta(t, 0.7, params.Temperature.Value, 0)
	assert.False(t, params.MaxTokens.Valid())
	assert.True(t, params.MaxCompletionTokens.Valid())
	assert.Equal(t, int64(150), params.MaxCompletionTokens.Value)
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
				"presence_penalty": 0.2,
				"seed":             "invalid",
				"logprobs":         "yes",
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
				"presence_penalty": 0.1,
				"unknown_setting":  true,
			}),
		},
	}
	_, err := a.Translate(exec)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrInvalidProviderSettings)
}

func TestTranslate_ProviderSettingsMapping_RejectsOutOfRangePenalty(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "Hi"}}},
		},
		ModelOptions: &prompty.ModelOptions{
			ProviderSettings: prompty.MustJSONDocumentFromMap(map[string]any{
				"presence_penalty": float32(99),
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

func TestTranslate_ImagePartData(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	imgData := []byte{0xff, 0xd8, 0xff, 0xe0}
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.TextPart{Text: "What is this?"},
				prompty.MediaPart{MediaType: "image", Data: imgData, MIMEType: "image/jpeg"},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.NotNil(t, params.Messages[0].OfUser)
	parts := params.Messages[0].OfUser.Content.OfArrayOfContentParts
	require.Len(t, parts, 2)
	assert.NotNil(t, parts[1].OfImageURL)
	assert.Contains(t, parts[1].OfImageURL.ImageURL.URL, "data:image/jpeg;base64,")
}

func TestTranslate_ImagePartURL(t *testing.T) {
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
	require.NotNil(t, params.Messages[0].OfUser)
	parts := params.Messages[0].OfUser.Content.OfArrayOfContentParts
	require.Len(t, parts, 1)
	assert.NotNil(t, parts[0].OfImageURL)
	assert.Equal(t, "https://example.com/img.png", parts[0].OfImageURL.ImageURL.URL)
}

func TestTranslate_UserMessagePreservesTextImageOrder(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	imgData := []byte{0xff, 0xd8, 0xff}
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.TextPart{Text: "before "},
				prompty.MediaPart{MediaType: "image", Data: imgData, MIMEType: "image/jpeg"},
				prompty.TextPart{Text: " after"},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.NotNil(t, params.Messages[0].OfUser)
	parts := params.Messages[0].OfUser.Content.OfArrayOfContentParts
	require.Len(t, parts, 3)
	assert.NotNil(t, parts[0].OfText)
	assert.Equal(t, "before ", parts[0].OfText.Text)
	assert.NotNil(t, parts[1].OfImageURL)
	assert.NotNil(t, parts[2].OfText)
	assert.Equal(t, " after", parts[2].OfText.Text)
}

func TestTranslate_AudioPartData(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	audioData := []byte{0x01, 0x02, 0x03}
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.TextPart{Text: "Transcribe this"},
				prompty.MediaPart{MediaType: "audio", Data: audioData, MIMEType: "audio/mpeg"},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.NotNil(t, params.Messages[0].OfUser)
	parts := params.Messages[0].OfUser.Content.OfArrayOfContentParts
	require.Len(t, parts, 2)
	audio := parts[1].GetInputAudio()
	require.NotNil(t, audio)
	assert.Equal(t, "mp3", audio.Format)
}

func TestTranslate_AudioPartData_UnknownMIMERejected(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	audioData := []byte{0x01, 0x02, 0x03}
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{
				prompty.MediaPart{MediaType: "audio", Data: audioData, MIMEType: "audio/ogg"},
			}},
		},
	}
	_, err := a.Translate(exec)
	require.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
}

func TestTranslate_FilePartData(t *testing.T) {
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
	require.NotNil(t, params.Messages[0].OfUser)
	parts := params.Messages[0].OfUser.Content.OfArrayOfContentParts
	require.Len(t, parts, 1)
	assert.NotNil(t, parts[0].GetFile())
}

func TestTranslate_FilePartURLWithoutData_ReturnsErrMediaNotResolved(t *testing.T) {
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
	_, err := a.Translate(exec)
	require.Error(t, err)
	require.ErrorIs(t, err, adapter.ErrMediaNotResolved)
}

func TestTranslate_AssistantToolCalls(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleAssistant, Content: []prompty.ContentPart{
				prompty.TextPart{Text: "I will call the tool."},
				prompty.ToolCallPart{ID: "call_1", Name: "get_weather", Args: `{"location":"NYC"}`},
			}},
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 1)
	require.NotNil(t, params.Messages[0].OfAssistant)
	require.Len(t, params.Messages[0].OfAssistant.ToolCalls, 1)
	tc := params.Messages[0].OfAssistant.ToolCalls[0]
	assert.Equal(t, "call_1", tc.OfFunction.ID)
	assert.Equal(t, "get_weather", tc.OfFunction.Function.Name)
	assert.JSONEq(t, `{"location":"NYC"}`, tc.OfFunction.Function.Arguments)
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
	require.ErrorIs(t, err, adapter.ErrUnsupportedRole)
	assert.Contains(t, err.Error(), "unknown_role")
}

func TestParseResponse_TextOnly(t *testing.T) {
	t.Parallel()
	a := New()
	completion := &openai.ChatCompletion{
		Choices: []openai.ChatCompletionChoice{{
			Message: openai.ChatCompletionMessage{Content: "Hello back"},
		}},
	}
	resp, err := a.ParseResponse(completion)
	require.NoError(t, err)
	require.Len(t, resp.Content, 1)
	assert.Equal(t, "Hello back", resp.Content[0].(prompty.TextPart).Text)
}

func TestParseResponse_UsageBreakdown(t *testing.T) {
	t.Parallel()
	a := New()
	completion := &openai.ChatCompletion{
		Choices: []openai.ChatCompletionChoice{{
			Message: openai.ChatCompletionMessage{Content: "Hello back"},
		}},
		Usage: openai.CompletionUsage{
			PromptTokens:     10,
			CompletionTokens: 6,
			TotalTokens:      16,
			PromptTokensDetails: openai.CompletionUsagePromptTokensDetails{
				CachedTokens: 4,
			},
			CompletionTokensDetails: openai.CompletionUsageCompletionTokensDetails{
				ReasoningTokens: 2,
			},
		},
	}

	resp, err := a.ParseResponse(completion)
	require.NoError(t, err)
	assert.Equal(t, prompty.Usage{
		PromptTokens:              10,
		CompletionTokens:          6,
		TotalTokens:               16,
		PromptTokensCached:        4,
		CompletionTokensReasoning: 2,
		Known: []prompty.UsageCounter{
			prompty.UsagePrompt, prompty.UsageCompletion, prompty.UsageTotal,
			prompty.UsageCacheRead, prompty.UsageReasoning,
		},
		Mode: prompty.UsageCumulative,
	}, resp.Usage)
}

func TestParseResponse_FinishReason(t *testing.T) {
	t.Parallel()
	a := New()
	completion := &openai.ChatCompletion{
		Choices: []openai.ChatCompletionChoice{{
			Message:      openai.ChatCompletionMessage{Content: "done"},
			FinishReason: "stop",
		}},
	}
	resp, err := a.ParseResponse(completion)
	require.NoError(t, err)
	assert.Equal(t, "stop", resp.FinishReason)
}

func TestParseResponse_MissingToolCallTypeFailsClosed(t *testing.T) {
	t.Parallel()
	a := New()
	completion := &openai.ChatCompletion{
		Choices: []openai.ChatCompletionChoice{{
			Message: openai.ChatCompletionMessage{
				ToolCalls: []openai.ChatCompletionMessageToolCallUnion{{
					ID:   "call_1",
					Type: "",
					Function: openai.ChatCompletionMessageFunctionToolCallFunction{
						Name:      "get_weather",
						Arguments: `{"location":"NYC"}`,
					},
				}},
			},
		}},
	}
	_, err := a.ParseResponse(completion)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrMalformedArgs)
}

func TestParseResponse_UnknownToolCallTypeFailsClosed(t *testing.T) {
	t.Parallel()
	a := New()
	completion := &openai.ChatCompletion{
		Choices: []openai.ChatCompletionChoice{{
			Message: openai.ChatCompletionMessage{
				ToolCalls: []openai.ChatCompletionMessageToolCallUnion{{
					ID:   "call_1",
					Type: "custom",
					Function: openai.ChatCompletionMessageFunctionToolCallFunction{
						Name:      "get_weather",
						Arguments: `{"location":"NYC"}`,
					},
				}},
			},
		}},
	}
	_, err := a.ParseResponse(completion)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
}

func TestParseResponse_EmptyToolCallArgsFailsClosed(t *testing.T) {
	t.Parallel()
	a := New()
	completion := &openai.ChatCompletion{
		Choices: []openai.ChatCompletionChoice{{
			Message: openai.ChatCompletionMessage{
				ToolCalls: []openai.ChatCompletionMessageToolCallUnion{{
					ID:   "call_1",
					Type: "function",
					Function: openai.ChatCompletionMessageFunctionToolCallFunction{
						Name:      "get_weather",
						Arguments: "",
					},
				}},
			},
		}},
	}
	_, err := a.ParseResponse(completion)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrMalformedArgs)
}

func TestParseResponse_ToolCalls(t *testing.T) {
	t.Parallel()
	a := New()
	completion := &openai.ChatCompletion{
		Choices: []openai.ChatCompletionChoice{{
			Message: openai.ChatCompletionMessage{
				Content: "",
				ToolCalls: []openai.ChatCompletionMessageToolCallUnion{{
					ID:   "call_1",
					Type: "function",
					Function: openai.ChatCompletionMessageFunctionToolCallFunction{
						Name:      "get_weather",
						Arguments: `{"location":"NYC"}`,
					},
				}},
			},
		}},
	}
	resp, err := a.ParseResponse(completion)
	require.NoError(t, err)
	require.Len(t, resp.Content, 1)
	tc := resp.Content[0].(prompty.ToolCallPart)
	assert.Equal(t, "call_1", tc.ID)
	assert.Equal(t, "get_weather", tc.Name)
	assert.JSONEq(t, `{"location":"NYC"}`, tc.Args)
}

func TestParseResponse_NilCompletion(t *testing.T) {
	t.Parallel()
	a := New()
	_, err := a.ParseResponse(nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrInvalidResponse)
}

func TestParseResponse_EmptyChoices(t *testing.T) {
	t.Parallel()
	a := New()
	_, err := a.ParseResponse(&openai.ChatCompletion{Choices: nil})
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrEmptyResponse)
}

func TestParseResponse_EmptyContentAndNoToolCalls(t *testing.T) {
	t.Parallel()
	a := New()
	completion := &openai.ChatCompletion{
		Choices: []openai.ChatCompletionChoice{
			{Message: openai.ChatCompletionMessage{Content: ""}, FinishReason: "stop"},
		},
	}
	_, err := a.ParseResponse(completion)
	require.Error(t, err)
	assert.ErrorIs(t, err, adapter.ErrEmptyResponse)
}

func TestExecuteStream_NoClient(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture")) // no WithClient
	req, err := a.Translate(&prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{Role: prompty.RoleUser, Content: []prompty.ContentPart{prompty.TextPart{Text: "hi"}}},
		},
	})
	require.NoError(t, err)
	seq := a.StreamEvents(context.Background(), req)
	var gotErr error
	for _, e := range seq {
		gotErr = e
		break
	}
	require.Error(t, gotErr)
	assert.ErrorIs(t, gotErr, adapter.ErrNoClient)
}

func TestUsageFromOpenAI_MapsBreakdownFields(t *testing.T) {
	t.Parallel()

	got, err := usageFromOpenAI(openai.CompletionUsage{
		PromptTokens:     20,
		CompletionTokens: 8,
		TotalTokens:      28,
		PromptTokensDetails: openai.CompletionUsagePromptTokensDetails{
			CachedTokens: 7,
		},
		CompletionTokensDetails: openai.CompletionUsageCompletionTokensDetails{
			ReasoningTokens: 3,
		},
	})
	require.NoError(t, err)

	assert.Equal(t, prompty.Usage{
		PromptTokens:              20,
		CompletionTokens:          8,
		TotalTokens:               28,
		PromptTokensCached:        7,
		CompletionTokensReasoning: 3,
		Known: []prompty.UsageCounter{
			prompty.UsagePrompt, prompty.UsageCompletion, prompty.UsageTotal,
			prompty.UsageCacheRead, prompty.UsageReasoning,
		},
		Mode: prompty.UsageCumulative,
	}, got)
}

func TestTranslate_ResponseFormat(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"answer": map[string]any{"type": "string"}},
		"required":             []string{"answer"},
		"additionalProperties": false,
	}
	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:    prompty.RoleUser,
				Content: []prompty.ContentPart{prompty.TextPart{Text: "Reply with JSON"}},
			},
		},
		ResponseFormat: &prompty.SchemaDefinition{
			Name:   "reply_schema",
			Schema: prompty.MustJSONDocumentFromMap(schema),
		},
	}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.NotNil(t, params.ResponseFormat.OfJSONSchema)
	js := params.ResponseFormat.OfJSONSchema.JSONSchema
	assert.Equal(t, "reply_schema", js.Name)
	assert.True(t, js.Strict.Value, "OpenAI ResponseFormat must use strict mode")
	// Strict mapping preserves an already closed, fully required source schema.
	gotSchema, ok := js.Schema.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "object", gotSchema["type"])
	assert.Equal(
		t,
		false,
		gotSchema["additionalProperties"],
		"strict mode requires additionalProperties: false",
	)
	// DoD: serialized request JSON must contain "strict":true
	raw, err := json.Marshal(params)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	rf, ok := m["response_format"].(map[string]any)
	require.True(t, ok, "response_format must be present in serialized JSON")
	jsonSchema, ok := rf["json_schema"].(map[string]any)
	require.True(t, ok)
	assert.Equal(
		t,
		true,
		jsonSchema["strict"],
		"serialized JSON must contain strict: true for OpenAI strict mode",
	)
}

func TestTranslate_ResponseFormat_ExplicitlyLoweredSchema(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"nickname": map[string]any{"type": "string"},
			"profile": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"bio": map[string]any{"type": "string"},
				},
			},
		},
		"required": []string{"profile"},
	}
	original := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"nickname": map[string]any{"type": "string"},
			"profile": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"bio": map[string]any{"type": "string"},
				},
			},
		},
		"required": []string{"profile"},
	}

	exec := &prompty.PromptExecution{
		Messages: []prompty.ChatMessage{
			{
				Role:    prompty.RoleUser,
				Content: []prompty.ContentPart{prompty.TextPart{Text: "Reply with JSON"}},
			},
		},
		ResponseFormat: &prompty.SchemaDefinition{
			Name:   "reply_schema",
			Schema: prompty.MustJSONDocumentFromMap(schema),
		},
	}
	compiled, compileErr := prompty.CompileProviderSchema(prompty.SchemaCompileRequest{
		Source: exec.ResponseFormat.Schema, Role: prompty.SchemaOutput,
		Profile: prompty.ProfileIdentity{Provider: "openai", Endpoint: "https://fixture.invalid", Model: "fixture"},
		Policy: prompty.SchemaPolicy{
			Mode:              prompty.SchemaLowering,
			AllowedTransforms: []string{LoweringCloseObject, LoweringRequiredNullable},
		},
		Validator: prompty.NewJSONSchemaValidator(nil),
	}, a)
	require.NoError(t, compileErr)
	require.Len(t, compiled.Report().Transformations, 4)
	exec.ResponseFormat.Schema = compiled.Translated()
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.NotNil(t, params.ResponseFormat.OfJSONSchema)

	gotSchema, ok := params.ResponseFormat.OfJSONSchema.JSONSchema.Schema.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, false, gotSchema["additionalProperties"])
	assert.ElementsMatch(t, []string{"profile", "nickname"}, gotSchema["required"])
	nickname := gotSchema["properties"].(map[string]any)["nickname"].(map[string]any)
	assert.Equal(t, map[string]any{"type": "null"}, nickname["anyOf"].([]any)[1])
	profile := gotSchema["properties"].(map[string]any)["profile"].(map[string]any)
	assert.Equal(t, false, profile["additionalProperties"])
	assert.ElementsMatch(t, []string{"bio"}, profile["required"])
	bio := profile["properties"].(map[string]any)["bio"].(map[string]any)
	assert.Equal(t, map[string]any{"type": "null"}, bio["anyOf"].([]any)[1])
	assert.Equal(t, original, schema, "strict normalization must not mutate caller-owned schema")
}

func TestTranslate_BatchedToolResultsSurviveOpenAITranslation(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))

	assistant := prompty.ChatMessage{
		Role: prompty.RoleAssistant,
		Content: []prompty.ContentPart{
			prompty.ToolCallPart{ID: "tool-1", Name: "lookup", Args: `{}`},
			prompty.ToolCallPart{ID: "tool-2", Name: "weather", Args: `{}`},
		},
	}
	toolFollowUp := prompty.ChatMessage{
		Role: prompty.RoleTool,
		Content: []prompty.ContentPart{
			prompty.ToolResultPart{
				ToolCallID: "tool-1",
				Name:       "lookup",
				Content:    []prompty.ContentPart{prompty.TextPart{Text: "lookup invalid"}},
				IsError:    false,
			},
			prompty.ToolResultPart{
				ToolCallID: "tool-2",
				Name:       "weather",
				Content:    []prompty.ContentPart{prompty.TextPart{Text: "weather invalid"}},
				IsError:    false,
			},
		},
	}
	translatedExec := prompty.NewExecution([]prompty.ChatMessage{prompty.NewUserMessage("hi")}).
		AddMessage(assistant).
		AddMessage(toolFollowUp)

	params, err := a.Translate(translatedExec)
	require.NoError(t, err)
	require.Len(t, params.Messages, 4)
	require.NotNil(t, params.Messages[2].OfTool)
	require.NotNil(t, params.Messages[3].OfTool)
	assert.Equal(t, "tool-1", params.Messages[2].OfTool.ToolCallID)
	assert.Equal(t, "lookup invalid", params.Messages[2].OfTool.Content.OfString.Value)
	assert.Equal(t, "tool-2", params.Messages[3].OfTool.ToolCallID)
	assert.Equal(t, "weather invalid", params.Messages[3].OfTool.Content.OfString.Value)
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
	require.NotNil(t, params.Stop.OfStringArray)
	assert.Equal(t, []string{"STOP", "END"}, params.Stop.OfStringArray)
}

func TestTranslate_EmptyMessages(t *testing.T) {
	t.Parallel()
	a := New(WithModel("fixture"))
	exec := &prompty.PromptExecution{Messages: nil}
	params, err := a.Translate(exec)
	require.NoError(t, err)
	require.NotNil(t, params)
	assert.Empty(t, params.Messages)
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
