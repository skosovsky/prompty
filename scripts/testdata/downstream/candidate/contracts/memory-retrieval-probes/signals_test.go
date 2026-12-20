package compatibility_test

import (
	"errors"
	"testing"

	"github.com/skosovsky/memy"
	"github.com/skosovsky/ragy/retrieval"
)

func TestRankOnlyVersusObservedZero(t *testing.T) {
	// Arrange.
	s := memy.Scope{Tenant: "t", Namespace: "n", Subject: "s"}
	a := adapter{[]retrieval.Document[meta]{
		{ID: "a", Rank: 1, Meta: meta{s, 1}},
		{ID: "b", Rank: 2, Meta: meta{s, 1}, ScoreState: retrieval.ScorePresent, ScoreSemantics: "fixture/v1", Score: 0},
	}}
	// Act.
	got, err := a.Search(t.Context(), s, "q", memy.SearchOptions{MaxCandidates: 2})
	a.docs[1].ScoreSemantics = "other"
	_, other := a.Search(t.Context(), s, "q", memy.SearchOptions{MaxCandidates: 2})
	// Assert.
	if err != nil || len(got.Candidates) != 2 || !errors.Is(other, memy.ErrUnsupported) {
		t.Fatal(got, err, other)
	}
	x, y := got.Candidates[0], got.Candidates[1]
	if x.Signals[0].Score.Present || y.Signals[0].Score != memy.ScoreOf(0) || x.Score != memy.ScoreOf(1) || y.Score != memy.ScoreOf(.5) {
		t.Fatal(x, y)
	}
}
