package responsehistory_test

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter/openai/migration/responsehistory"
)

func TestRebuildFromTrustedArchive(t *testing.T) {
	t.Parallel()
	// Arrange
	profile := prompty.CapabilityProfile{
		Identity: prompty.ProfileIdentity{
			Provider: "openai.responses",
			Endpoint: "https://fixture.invalid/v1",
			Model:    "fixture",
		},
		Provenance: "local",
		Capabilities: map[string]prompty.CapabilitySupport{
			prompty.CapabilityResponseRetrieve: prompty.CapabilitySupported,
			prompty.CapabilityProviderState:    prompty.CapabilitySupported,
		},
	}
	handle := prompty.RemoteResponseHandle{
		Format:         prompty.RemoteResponseWireFormat,
		Identity:       profile.Identity,
		AccountBinding: "fixture-account",
		ProviderID:     "resp_fixture",
		Status:         prompty.RemoteResponseCompleted,
		Store:          true,
	}
	document, err := prompty.EncodeRemoteResponseHandle(handle)
	require.NoError(t, err)
	raw := `{"id":"resp_fixture","model":"fixture","status":"completed","output":[{"type":"message","role":"assistant","status":"completed","id":"intro","phase":"commentary","content":[{"type":"output_text","text":"Checking...","annotations":[]}]},{"type":"message","role":"assistant","status":"completed","id":"final","phase":"final_answer","content":[{"type":"output_text","text":"answer","annotations":[]}]}]}`
	archive := []byte(`{"handle":` + string(document) + `,"response":` + raw + `}`)
	trusted := responsehistory.Binding{
		Account: handle.AccountBinding,
		Profile: profile,
		ID:      handle.ProviderID,
		Digest:  sha256.Sum256(archive),
	}
	// Act
	rebuilt, err := responsehistory.Rebuild(t.Context(), archive, trusted)
	// Assert
	require.NoError(t, err)
	result, err := prompty.DecodeResponseJSON(rebuilt)
	require.NoError(t, err)
	text, err := result.CompletedText()
	require.NoError(t, err)
	require.Equal(t, "answer", text)
	require.Contains(t, string(rebuilt), "commentary")
	require.True(t, json.Valid(archive))
	require.Equal(t, trusted.Digest, sha256.Sum256(archive))
	assertDamagedArchivesRejected(t, archive, trusted)
}

func assertDamagedArchivesRejected(t *testing.T, archive []byte, trusted responsehistory.Binding) {
	t.Helper()
	for _, kind := range []string{"account", "profile", "digest", "id", "phase", "raw_id", "message_id", "status", "schema"} {
		b := trusted
		source := string(archive)
		switch kind {
		case "account":
			b.Account = "foreign"
		case "profile":
			b.Profile.Identity.Model = "foreign"
		case "digest":
			b.Digest = [32]byte{}
		case "id":
			b.ID = "resp_other"
		case "phase":
			source = strings.Replace(source, "final_answer", "commentary", 1)
		case "status":
			source = strings.Replace(source, `"status":"completed"`, `"status":"failed"`, 1)
		case "message_id":
			source = strings.Replace(source, `"id":"final"`, `"id":123`, 1)
		case "raw_id":
			source = strings.Replace(source, `"id":"resp_fixture"`, `"id":"resp_other"`, 1)
		case "schema":
			source = strings.Replace(
				source,
				`"handle":{`,
				`"handle":{"output_schema_digest":"`+strings.Repeat("a", 64)+`",`,
				1,
			)
		}
		if source != string(archive) {
			b.Digest = sha256.Sum256([]byte(source))
		}
		out, rebuildErr := responsehistory.Rebuild(t.Context(), []byte(source), b)
		require.Error(t, rebuildErr, kind)
		require.Empty(t, out)
	}
}
