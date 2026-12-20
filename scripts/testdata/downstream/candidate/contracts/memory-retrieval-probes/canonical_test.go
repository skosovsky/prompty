package compatibility_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skosovsky/contexty"
	"github.com/skosovsky/memy"
	"github.com/skosovsky/memy/reference"
	"github.com/skosovsky/memy/store/memory"
	"github.com/skosovsky/ragy/retrieval"
)

func TestCanonicalRecallProjectedRagyContextyForget(t *testing.T) {
	// Arrange: real canonical engine with offline host ports.
	ctx := t.Context()
	scope := memy.Scope{Tenant: "tenant", Namespace: "knowledge", Subject: "user"}
	clock := reference.NewClock(time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC))
	authority := reference.NewPolicy(func(a string) string { return a })
	authority.Grant("user", scope, "auth/v1", memy.ActionPropose, memy.ActionAccept, memy.ActionCommit, memy.ActionRead, memy.ActionForget)
	sources := reference.NewRegistry[string](memy.JSONCodec[string]{})
	source := memy.Source[string]{ID: "source", Revision: "r1", Reference: "document/section"}
	if err := sources.Put(scope, source); err != nil {
		t.Fatal(err)
	}
	engine, err := memy.New(memy.Config[string, string, string]{Store: memory.New(), Authority: authority, Sources: sources, Clock: clock, Retention: reference.Retain[string]{Version: "retention/v1", ExpiresAt: clock.Now().Add(time.Hour)}, PayloadCodec: memy.JSONCodec[string]{}, ReferenceCodec: memy.JSONCodec[string]{}})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := engine.Remember(ctx, "user", scope, "proposal", "assist", memy.Suggestion[string, string]{Payload: "canonical knowledge", Sources: []memy.Source[string]{source}, Extractor: "host/v1", Evidence: "source excerpt", ObservedAt: clock.Now(), Valid: memy.Interval{Known: true, From: clock.Now()}})
	if err != nil {
		t.Fatal(err)
	}
	acceptance, err := engine.Accept(ctx, "user", scope, proposal.ID, proposal.Digest, proposal.Revision, "assist")
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := engine.Commit(ctx, "user", scope, "assist", memy.CommitRequest{OperationID: "commit", RecordID: "record", ProposalID: proposal.ID, Acceptance: acceptance, Reconcile: memy.Reconciliation{Mode: memy.Append, PolicyVersion: "resolver/v1", Basis: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	// Fake retrieval intentionally returns hostile/stale index payload; only IDs/revisions enter memy.
	search := adapter{docs: []retrieval.Document[meta]{{ID: "record", Content: "INDEX PAYLOAD MUST NOT LEAK", Rank: 1, Meta: meta{scope, receipt.Revision}}, {ID: "record", Content: "STALE", Rank: 2, Meta: meta{scope, receipt.Revision + 100}}}}
	options := memy.RecallOptions{Read: memy.ReadOptions{Purpose: "assist"}, Search: memy.SearchOptions{MaxCandidates: 10}, Limit: 10}
	projector := reference.ProjectorFunc[string, string, string]{PolicyVersion: "projection/v1", Apply: func(ctx context.Context, r memy.Record[string, string]) (string, error) { return r.Payload, ctx.Err() }}
	recall := func() (memy.ProjectedRecallResult[string, string], error) {
		return memy.RecallProjected(ctx, engine, "user", scope, "query", search, memy.ScoreRanker[string, string]{}, options, projector, nil)
	}
	// Act: real canonical checks and projection followed by real context compilation.
	out, err := recall()
	if err != nil {
		t.Fatal(err)
	}
	// Assert: stale revision rejected and canonical payload used instead of index content.
	if len(out.Projections) != 1 || out.Projections[0].Output != "canonical knowledge" || out.Progress.CanonicalFiltered != 1 {
		t.Fatalf("recall=%+v", out)
	}
	a := contexty.NewMemoryBlock(scope.Key()+"/record", contexty.TextPayload(out.Projections[0].Output)).WithPersistence(contexty.ArtifactPersistenceSkip)
	a.Lifecycle = contexty.ArtifactLifecycleEphemeral
	contextEngine := contexty.NewEngine(contexty.WithArtifactMaterialization(contexty.ArtifactMaterializationPolicy{Identity: contexty.Descriptor{ID: "consumer", Revision: "1"}, Materialize: func(ctx context.Context, a contexty.ContextArtifact) (contexty.ArtifactRepresentation, error) {
		return contexty.ArtifactRepresentation{Role: contexty.RoleUser, Parts: []contexty.ContentPart{contexty.TextPart{Text: a.Payload.PlainText()}}}, ctx.Err()
	}}))
	compiled, err := contextEngine.CompileSnapshot(ctx, contexty.CompileRequest{CompilationID: "canonical", TurnID: "turn", Artifacts: []contexty.ContextArtifact{a}})
	if err != nil || len(compiled.Artifacts) != 1 || compiled.Artifacts[0].Payload.PlainText() != "canonical knowledge" {
		t.Fatalf("compiled=%+v err=%v", compiled, err)
	}
	// Act: source becomes stale while index remains unchanged.
	source.Revision = "r2"
	if err := sources.Put(scope, source); err != nil {
		t.Fatal(err)
	}
	stale, err := recall()
	// Assert: stale source must not publish; error is allowed/expected fail-closed behavior.
	if err == nil && len(stale.Projections) != 0 {
		t.Fatalf("stale source published: %+v", stale)
	}
	if err != nil && !errors.Is(err, memy.ErrStaleInput) && !errors.Is(err, memy.ErrSourceUnavailable) {
		t.Fatalf("unexpected source failure: %v", err)
	}
	t.Logf("stale source: projections=%d err=%v", len(stale.Projections), err)
	source.Revision = "r1"
	if err := sources.Put(scope, source); err != nil {
		t.Fatal(err)
	}
	// Act: forget canonical state, leaving fake search candidates deliberately stale.
	purge, err := engine.Forget(ctx, "user", scope, "assist", memy.ForgetRequest{OperationID: "forget", Selector: memy.Selector{Kind: memy.SelectRecord, ID: "record"}, Expected: []memy.RevisionRef{{RecordID: "record", Revision: receipt.Revision}}, Reason: "fixture", PolicyVersion: "delete/v1", Limit: 100, MaxBytes: 1048576})
	if err != nil {
		t.Fatal(err)
	}
	after, err := recall()
	// Assert: revoked canonical record never restored by stale index candidate.
	if err != nil || len(after.Projections) != 0 || after.Progress.CanonicalFiltered != 2 || !purge.CanonicalComplete {
		t.Fatalf("after=%+v purge=%+v err=%v", after, purge, err)
	}
}
