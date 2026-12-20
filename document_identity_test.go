package prompty

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDocumentIdentity(t *testing.T) {
	t.Parallel()
	// Arrange
	d := documentIdentity{digest: sha256.New()}
	// Act
	d.record("{")
	d.record("} ")
	// Assert
	require.True(t, d.matches("{} "))
	require.False(t, d.matches(" {}"))
	require.False(t, d.matches("{}"))
}

func BenchmarkDocumentIdentity(b *testing.B) {
	const chunkSize = 8192
	doc := strings.Repeat(" ", 1<<20-2) + "{}"
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for b.Loop() {
		d := documentIdentity{digest: sha256.New()}
		for i := 0; i < len(doc); i += chunkSize {
			d.record(doc[i : i+chunkSize])
		}
		if !d.matches(doc) {
			b.Fatal("identity")
		}
	}
}
