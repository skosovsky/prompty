package prompty

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPausedWireWithoutRequiredRecord(t *testing.T) {
	t.Parallel()
	// Arrange
	r := NewResponse([]ContentPart{TextPart{CachePolicy: nil, Text: "prefix"}})
	r.Outcome = OutcomePaused
	r.FinishReason = "pause_turn"
	var policy WirePolicy
	policy.State = StatePreserve
	wire, err := MarshalResponse(r, policy)
	require.NoError(t, err)
	wire.MessageAnnotations = nil
	wire.ContinuationUnavailable = false
	// Act
	restored, err := UnmarshalResponse(wire)
	require.NoError(t, err)
	msg, err := restored.AssistantMessage()
	// Assert
	require.NoError(t, err)
	require.True(t, msg.ContinuationUnavailable)
	require.Len(t, msg.Content, 1)
}
