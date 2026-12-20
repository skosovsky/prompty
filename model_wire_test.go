package prompty

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPersistedModelRejectsAmbiguousInput(t *testing.T) {
	t.Parallel()
	exec := SimplePrompt("fixture")
	exec.ModelOptions = &ModelOptions{Model: "explicit"}
	wire, err := MarshalExecution(exec, WirePolicy{State: StatePreserve})
	require.NoError(t, err)
	raw, err := json.Marshal(wire)
	require.NoError(t, err)
	for _, fragment := range []string{`"model":"explicit","model":""`, `"mod\u0065l":"A","model":"B"`, `"model":"a\ud800"`, "\"model\":\"a\xff\"", `"model":"a b"`} {
		invalid := strings.Replace(string(raw), `"model":"explicit"`, fragment, 1)
		require.NotEqual(t, string(raw), invalid)

		_, decodeErr := DecodeExecutionJSON([]byte(invalid))

		require.Error(t, decodeErr)
	}
	for _, id := range []string{"a�", "a😀", "a\\ud800"} {
		exec.ModelOptions.Model = id
		preserved, marshalErr := MarshalExecution(exec, WirePolicy{State: StatePreserve})
		require.NoError(t, marshalErr)
		encoded, encodeErr := json.Marshal(preserved)
		require.NoError(t, encodeErr)
		restored, decodeErr := DecodeExecutionJSON(encoded)
		require.NoError(t, decodeErr)
		require.Equal(t, id, restored.ModelOptions.Model)
	}
}

func TestModelIdentityBeforeEncoding(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"a\xff", "a b", "a\t", "a\u00a0"} {
		exec := SimplePrompt("fixture")
		exec.ModelOptions = &ModelOptions{Model: id}
		_, err := MarshalExecution(exec, WirePolicy{State: StatePreserve})
		require.ErrorIs(t, err, ErrWireFormat)
		for _, identity := range []ProfileIdentity{{Model: id}, {Model: "fixture", ModelFamily: id}} {
			identity.Provider, identity.Endpoint = "fixture", "fixture"
			digest := strings.Repeat("0", 64)
			remote := RemoteResponseHandle{
				Format:         RemoteResponseWireFormat,
				Identity:       identity,
				AccountBinding: "fixture",
				ProviderID:     "resource",
				Status:         RemoteResponseCompleted,
			}
			cache := CacheResourceHandle{
				Format:         CacheResourceWireFormat,
				Identity:       identity,
				AccountBinding: "fixture",
				ProviderID:     "cachedContents/01",
				State:          CacheResourceUnknown,
				ContentDigest:  digest,
			}
			batch := BatchHandle{
				Format:         BatchWireFormat,
				Provider:       identity.Provider,
				Endpoint:       identity.Endpoint,
				AccountBinding: "fixture",
				ProviderID:     "batch",
				Status:         BatchRunning,
				Items: []BatchItemBinding{
					{ID: "a", OriginalID: "a", AttemptID: "b", Identity: identity, ExecutionDigest: digest},
				},
			}

			_, remoteErr := EncodeRemoteResponseHandle(remote)
			_, cacheErr := EncodeCacheResourceHandle(cache)
			_, batchErr := EncodeBatchHandle(batch)

			require.ErrorIs(t, remoteErr, ErrRemoteResponse)
			require.ErrorIs(t, cacheErr, ErrCacheResource)
			require.ErrorIs(t, batchErr, ErrBatch)
		}
	}
}

func TestResponseBindingRejectsLossyEncoding(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"model", "family", "provider", "schema", "reported"} {
		response := NewResponse([]ContentPart{TextPart{Text: "fixture"}})
		response.Outcome = OutcomeCompleted
		response.Diagnostics.Profile = validCapabilityProfileFixture().Identity
		wire, err := MarshalResponse(response, WirePolicy{State: StatePreserve})
		require.NoError(t, err)
		bad := "a\xff"
		switch field {
		case "model":
			response.Diagnostics.Profile.Model = bad
		case "provider":
			response.Diagnostics.Profile.Provider = bad
		case "family":
			response.Diagnostics.Profile.ModelFamily = bad
		case "reported":
			response.Model = bad
		case "schema":
			response.Diagnostics.Schemas = append(
				response.Diagnostics.Schemas,
				SchemaCompilationReport{Profile: ProfileIdentity{Model: bad}},
			)
		}
		wire.Model, wire.Diagnostics = response.Model, response.Diagnostics

		_, writeErr := MarshalResponse(response, WirePolicy{State: StatePreserve})
		_, readErr := UnmarshalResponse(wire)

		require.Error(t, writeErr)
		require.Error(t, readErr)
	}
}
