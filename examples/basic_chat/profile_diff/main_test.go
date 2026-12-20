package main

import (
	"encoding/json"
	"os"

	"google.golang.org/genai"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	"github.com/skosovsky/prompty/adapter/gemini"

	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProfileChange(t *testing.T) {
	t.Parallel()
	var report strings.Builder
	transport := new(denyTransport)

	err := compare(&report, "testdata/before.json", "testdata/after.json", transport)

	require.NoError(t, err)
	require.Zero(t, transport.calls.Load())
	lines := strings.Split(strings.TrimSpace(report.String()), "\n")
	require.Len(t, lines, 3)
	for i, expected := range []string{"allow -> deny(max_tokens)", "allow -> allow", "deny(chat_tools) -> deny(chat_tools)"} {
		require.Contains(t, lines[i], expected+" max_tokens=1024->512")
		require.Regexp(t, `^[a-z0-9-]+ [a-f0-9]{64} -> [a-f0-9]{64} `, lines[i])
	}
	require.NotContains(t, report.String(), "PRIVATE_REQUEST_MARKER")
	require.NotContains(t, report.String(), "fixture")
	require.NotContains(t, report.String(), "testdata")
}

func TestNoModelInheritance(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"testdata/before.json", "testdata/after.json"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(file)
			require.NoError(t, err)
			var profiles []prompty.CapabilityProfile
			require.NoError(t, json.Unmarshal(raw, &profiles))
			provider := gemini.New(gemini.WithProfiles(endpoint, profiles...), gemini.WithModel("target-old"))
			old, err := adapter.Prepare(provider, prompty.SimplePrompt("fixture"), "")
			require.NoError(t, err)
			response, err := provider.ParseResponseForProfile(
				&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{
						{
							Content: &genai.Content{
								Parts: []*genai.Part{{Text: "fixture", ThoughtSignature: []byte("opaque")}},
							},
							FinishReason: genai.FinishReasonStop,
						},
					},
				},
				old.Diagnostics().Profile,
			)
			require.NoError(t, err)
			message, err := response.AssistantMessage()
			require.NoError(t, err)
			original := prompty.SimplePrompt("fixture")
			original.ModelOptions = &prompty.ModelOptions{MaxTokens: new(int64(1536))}
			changed := original.Clone()
			changed.ModelOptions.Model = "target"
			signed := prompty.SimplePrompt("fixture").AddMessage(message)
			foreign := signed.Clone()
			foreign.ModelOptions = &prompty.ModelOptions{Model: "target"}

			_, oldBudget := adapter.Prepare(provider, original, "")
			_, newBudget := adapter.Prepare(provider, changed, "")
			_, oldSignature := adapter.Prepare(provider, signed, "")
			_, newSignature := adapter.Prepare(provider, foreign, "")

			require.NoError(t, oldBudget)
			require.ErrorIs(t, newBudget, adapter.ErrCapabilityRequirement)
			require.NoError(t, oldSignature)
			require.ErrorIs(t, newSignature, prompty.ErrStateDestination)
		})
	}
}

func TestProfileFileRejectsAmbiguousIdentity(t *testing.T) {
	t.Parallel()
	transport := new(denyTransport)
	raw, err := os.ReadFile("testdata/before.json")
	require.NoError(t, err)
	for _, replacement := range []string{`"model":"old","model":"target"`, `"model":"old","Model":"target"`, `"model":"target\ud800"`} {
		modified := strings.Replace(string(raw), `"model": "target"`, replacement, 1)
		require.NotEqual(t, string(raw), modified)

		_, parseErr := parseProfiles([]byte(modified), transport)

		require.ErrorIs(t, parseErr, errProfile)
		require.Zero(t, transport.calls.Load())
	}
}
