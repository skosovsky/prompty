package manifest

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestManifestRejectsAmbiguousModel(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		`{"model_options":{"model":"A","model":"B"}}`,
		`{"model_options":{"model":"A"},"Model_Options":{"model":"B"}}`,
		`{"model_options":{"model":"A\ud800"}}`,
	} {
		var raw RawManifest

		err := NewJSONParser().Unmarshal([]byte(source), &raw)

		require.Error(t, err)
		require.Nil(t, raw.ModelOptions)
	}
	_, err := DecodeModelOptions(map[string]any{"model": "a\xff"})
	require.Error(t, err)
}
