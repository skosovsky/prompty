//go:build e2e

package adapter_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestE2EOfflineExperiments runs the SDK fixtures only in the source workspace.
// Ordinary core builds and downstream imports have no SDK requirement.
func TestE2EOfflineExperiments(t *testing.T) {
	// Arrange.
	workspace, err := filepath.Abs("../go.work")
	require.NoError(t, err)
	cmd := exec.CommandContext(
		t.Context(),
		"go",
		"test",
		"-mod=readonly",
		"-race",
		"-v",
		"-count=1",
		"./testdata/experiments",
	)
	cmd.Env = append(os.Environ(), "GOWORK="+workspace)
	// Act.
	output, err := cmd.CombinedOutput()
	// Assert.
	log := string(output)
	t.Log(log)
	require.NoError(t, err)
	require.NotContains(t, log, "--- SKIP:")
	for _, name := range []string{"TestCountInput", "TestDisclosure", "TestNamedAnswers", "TestDecisionFailures", "TestRouting", "TestConsumerPolicy", "TestLocalEstimates", "TestSchemaBaseline", "TestCanceledDecisions", "TestBlockedInput", "TestRecordedShapes", "TestPresenceCounterexample", "TestGeminiPresenceCounterexample"} {
		require.Contains(t, log, "--- PASS: "+name+" (")
	}
}
