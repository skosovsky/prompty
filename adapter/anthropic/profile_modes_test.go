package anthropic

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

func TestHostedCapabilitiesWithCacheAndNativeMode(t *testing.T) {
	t.Parallel()
	provider, calls, _ := hostedRequestFixture(t)
	provider.defaultModel = "other"
	p := &provider.profiles[0]
	p.Capabilities[prompty.CapabilityCacheMarker] = prompty.CapabilitySupported
	p.Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	p.ForbiddenCombinations = [][]string{{prompty.CapabilityHostedWebSearch, prompty.CapabilityCacheMarker}}
	exec := prompty.SimplePrompt("fixture")
	exec.ModelOptions = &prompty.ModelOptions{Model: "fixture"}
	exec.HostedTools = []prompty.HostedToolRequest{{Kind: HostedWebSearch}}
	exec.Messages[0].CachePolicy = &prompty.CachePolicy{
		Mechanism: prompty.CacheBlockMarker,
		Mode:      prompty.CacheRequired,
		Provider:  "anthropic",
	}
	advisory := exec.Clone()
	advisory.Messages[0].CachePolicy.Mode = prompty.CacheAdvisory
	advisory.Requirements.Capabilities = []string{prompty.CapabilityNativeStream}

	_, err := adapter.NewClient(provider).Execute(t.Context(), exec)
	prepared, nativeErr := adapter.Prepare(provider, advisory, prompty.StreamNative)

	require.ErrorIs(t, err, adapter.ErrUnsupportedCombination)
	require.Zero(t, calls.Load())
	require.NoError(t, nativeErr)
	require.Equal(t, prompty.CacheUnsupported, prepared.Diagnostics().Cache[0].Disposition)
	require.NotNil(t, advisory.Messages[0].CachePolicy)
}
