package main

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/skosovsky/prompty"
	d "github.com/skosovsky/prompty/integration/toolsy"
	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"
)

func TestClinic(t *testing.T) {
	if phase := os.Getenv("CLINIC_FIXTURE_PHASE"); phase != "" {
		run := manualBooking
		if os.Getenv("CLINIC_VARIANT") == "after" {
			run = adaptedBooking
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		c := newClinic(t)
		if phase == "cancel" {
			cancel()
		}
		if phase == "lost-state" {
			c.removeSignature(t)
		}
		if phase == "revoked" {
			c.revoked = true
		}
		status, err := run(ctx, c, phase)
		switch phase {
		case "run":
			require.ErrorIs(t, err, toolsy.ErrPause)
		case "cancel":
			require.ErrorIs(t, err, context.Canceled)
		case "lost-state":
			require.ErrorIs(t, err, p.ErrStateUnavailable)
		case "revoked":
			require.ErrorIs(t, err, d.ErrAccess)
		case "tampered":
			require.ErrorIs(t, err, d.ErrDecision)
		case "partial":
			require.ErrorIs(t, err, d.ErrUnknown)
		case "continue":
			require.NoError(t, err)
			require.Equal(t, "waiting-for-doctor", status)
			return
		default:
			t.Fatalf("expected process interruption at %s", phase)
		}
		require.Empty(t, status)
		return
	}
	for _, variant := range []string{"before", "after"} {
		for _, scenario := range []string{"restart", "tampered", "missing-alert", "missing-request", "revoked", "lost-state", "cancel"} {
			t.Run(variant+"/"+scenario, func(t *testing.T) {
				// Arrange. Model history, authority and the two downstream effects are independent.
				dir := t.TempDir()
				secret := make([]byte, 32)
				_, err := rand.Read(secret)
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(filepath.Join(dir, "secret"), secret, 0600))
				executable, err := os.Executable()
				require.NoError(t, err)
				run := func(phase string, exit int) {
					t.Helper()
					cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestClinic$")
					cmd.Dir = dir
					cmd.Env = append(os.Environ(), "CLINIC_FIXTURE_PHASE="+phase, "CLINIC_VARIANT="+variant)
					out, err := cmd.CombinedOutput()
					if exit == 0 {
						require.NoError(t, err, "%s", out)
						return
					}
					var failed *exec.ExitError
					require.ErrorAs(t, err, &failed, "%s", out)
					require.Equal(t, exit, failed.ExitCode(), "%s", out)
				}
				count := func(event string) int {
					data, err := os.ReadFile(filepath.Join(dir, "events"))
					if errors.Is(err, os.ErrNotExist) {
						return 0
					}
					require.NoError(t, err)
					return strings.Count(string(data), event+"\n")
				}
				// Act. No effect before approval. Crash after the durable receipt.
				run("run", 0)
				require.Zero(t, count("request")+count("alert"))
				effects := 0
				switch scenario {
				case "lost-state", "cancel":
					run(scenario, 0)
				default:
					run("approve", 89)
					effects = 1
					switch scenario {
					case "tampered":
						require.NoError(t, os.WriteFile(filepath.Join(dir, "consent"), []byte(`"AQ=="`), 0600))
						run("tampered", 0)
					case "restart":
						run("continue", 0)
						run("continue", 0)
					case "revoked":
						run("revoked", 0)
					default:
						require.NoError(t, os.WriteFile(filepath.Join(dir, scenario), []byte("unavailable"), 0600))
						run("partial", 0)
					}
				}
				// Assert. No appointment confirmation and no extra model turn while waiting.
				require.Equal(t, 1, count("model"))
				require.Equal(t, effects, count("request"))
				require.Equal(t, effects, count("alert"))
				require.Zero(t, count("visit"))
				if scenario == "missing-request" || scenario == "missing-alert" || scenario == "restart" {
					require.Positive(t, count("check-request-proof"))
					require.Equal(t, count("check-request-proof"), count("check-alert-proof"))
				}
				t.Logf("Clinic %s Run->Continue limit=1 model=%d request=%d alert=%d visits=%d scenario=%s", variant, count("model"), count("request"), count("alert"), count("visit"), scenario)
			})
		}
	}
}
