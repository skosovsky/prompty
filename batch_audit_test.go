package prompty

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// FuzzAuditBatch exercises the host's bounded record reader and the wire codec.
func FuzzAuditBatch(f *testing.F) {
	// Arrange.
	const limit = 4096
	h := BatchHandle{
		Format:         BatchWireFormat,
		Provider:       "fixture",
		Endpoint:       "https://fixture.invalid",
		AccountBinding: "host",
		ProviderID:     "batch_fixture",
		Status:         BatchEnded,
		Items: []BatchItemBinding{
			{
				ID:         "one",
				OriginalID: "one",
				AttemptID:  "a",
				Identity: ProfileIdentity{
					Provider: "fixture",
					Endpoint: "https://fixture.invalid",
					Model:    "fixture",
				},
				ExecutionDigest: strings.Repeat("a", 64),
			},
		},
	}
	raw, err := EncodeBatchHandle(h)
	require.NoError(f, err)
	valid := string(raw)
	for _, bad := range []string{
		`{"format":"prompty.batch","status":"ended","items":[null]}`, `{"format":"unknown"`,
		strings.Replace(valid, BatchWireFormat, "prompty.batch.v2", 1),
		strings.Replace(valid, "{", `{"version":2,`, 1),
		strings.Replace(valid, "{", `{"format":"prompty.batch",`, 1),
		valid[:len(valid)-1],
	} {
		_, err = DecodeBatchHandle([]byte(bad))
		require.Error(f, err)
		f.Add([]byte(bad))
	}
	h.Items = append(h.Items, h.Items[0])
	duplicate, err := json.Marshal(h)
	require.NoError(f, err)
	_, err = DecodeBatchHandle(duplicate)
	require.Error(f, err)
	f.Add(duplicate)
	f.Add([]byte(raw))
	for _, n := range []int{limit - 1, limit, limit + 1} {
		padded := append([]byte(valid), bytes.Repeat([]byte(" "), n-len(valid))...)
		_, err = decodeQueueRecord(padded, limit)
		require.Equal(f, n > limit, err != nil)
		f.Add(padded)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		// Act.
		handle, err := decodeQueueRecord(b, limit)
		// Assert.
		if len(b) > limit {
			require.Error(t, err)
			return
		}
		if err != nil {
			return
		}
		encoded, err := EncodeBatchHandle(handle)
		require.NoError(t, err)
		restored, err := DecodeBatchHandle(encoded)
		require.NoError(t, err)
		again, err := EncodeBatchHandle(restored)
		require.NoError(t, err)
		require.Equal(t, encoded, again)
	})
}

func decodeQueueRecord(raw []byte, limit int) (BatchHandle, error) {
	if len(raw) > limit {
		return BatchHandle{}, ErrBatch
	}
	return DecodeBatchHandle(raw)
}
