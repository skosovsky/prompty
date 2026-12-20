package compat

import (
	"context"
	"errors"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
	"testing"

	p "github.com/skosovsky/prompty"
	t "github.com/skosovsky/toolsy"
)

func TestEmptyGrantCannotAdmitWrite(tst *testing.T) {
	for _, names := range [][]string{nil, {}} {
		// Arrange
		var calls []string
		reg, err := t.NewRegistry(rawTool{"write", &calls, ""})
		if err != nil {
			tst.Fatal(err)
		}
		view, err := reg.View(t.RegistryViewSpec{ToolNames: []string{"write"}})
		if err != nil {
			tst.Fatal(err)
		}
		// Act
		b, err := dispatch.New(tst.Context(), view, dispatch.Config{
			Destination: p.ProfileIdentity{Provider: "fixture", Endpoint: "https://fixture.invalid", Model: "fixture"},
			Access: func(context.Context) (dispatch.Grant, error) {
				return dispatch.Grant{Names: names, ViewID: view.Snapshot().ID}, nil
			},
		})
		// Assert
		if b != nil || !errors.Is(err, dispatch.ErrAccess) || len(calls) != 0 {
			tst.Fatalf("calls=%v cause=%v", calls, err)
		}
	}
}
func TestAdmissionRejectsUnusableResponseBeforeTools(tst *testing.T) {
	// Arrange.
	calls := []string{}
	validator, exec := setup(tst, rawTool{"write", &calls, ""})
	for _, tc := range []struct {
		name        string
		outcome     p.Outcome
		unavailable bool
		cause       error
	}{{"incomplete", p.OutcomeIncomplete, false, p.ErrResponseOutcome}, {"refusal", p.OutcomeRefusal, false, p.ErrResponseOutcome}, {"state_lost", p.OutcomeToolCalls, true, p.ErrStateUnavailable}} {
		tst.Run(tc.name, func(tst *testing.T) {
			resp := p.NewResponse([]p.ContentPart{p.ToolCallPart{ID: "c", Name: "write", Args: `{"id":1}`}})
			resp.Outcome = tc.outcome
			resp.ContinuationUnavailable = tc.unavailable
			// Act.
			batch, err := p.AdmitToolCalls(tst.Context(), exec, resp, validator)
			// Assert.
			if !errors.Is(err, tc.cause) || len(batch) != 0 {
				tst.Fatalf("batch=%v err=%v", batch, err)
			}
		})
	}
}
