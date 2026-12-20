package prompty

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStructuredArraySeparators(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{"[]", true}, {"[{}]", true}, {"[{},{}]", true},
		{"[,{}]", false}, {"[{},,{}]", false}, {"[{},]", false}, {"[{}{}]", false},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			parser := newStructuredStreamParser[struct{}]()
			var parseErr error
			// Act: split every separator and object boundary into individual chunks.
			for _, ch := range tc.raw {
				if _, parseErr = parser.feed(string(ch)); parseErr != nil {
					break
				}
			}
			if parseErr == nil {
				parseErr = parser.finish()
			}
			// Assert.
			if tc.valid {
				require.NoError(t, parseErr)
			} else {
				require.Error(t, parseErr)
			}
		})
	}
}
