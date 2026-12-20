package experiments

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	claude "github.com/anthropics/anthropic-sdk-go/v2"
	p "github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	"github.com/skosovsky/prompty/adapter/anthropic"
	"github.com/skosovsky/prompty/adapter/gemini"
	"github.com/stretchr/testify/require"
)

// These test decorators serialize the countable subset during the single
// translation performed by Prepare. No getter for the SDK request is needed.
type snapshot struct {
	profile           p.ProfileIdentity
	path, body, parts string
	translations      int
}

type imageAdapter struct {
	*gemini.Adapter
	frozen snapshot
}

func (a *imageAdapter) Translate(e *p.PromptExecution) (*gemini.Request, error) {
	a.frozen.translations++
	req, err := a.Adapter.Translate(e)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(map[string]any{"contents": req.Contents})
	a.frozen.body = string(raw)
	a.frozen.path = "/v1beta/models/" + req.Model + ":countTokens"
	a.frozen.parts = "text,image"
	return req, err
}

type pdfAdapter struct {
	*anthropic.Adapter
	frozen snapshot
}

func (a *pdfAdapter) Translate(e *p.PromptExecution) (*claude.MessageNewParams, error) {
	a.frozen.translations++
	req, err := a.Adapter.Translate(e)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(map[string]any{"messages": req.Messages, "model": req.Model, "tools": req.Tools})
	a.frozen.body = string(raw)
	a.frozen.path = "/v1/messages/count_tokens"
	a.frozen.parts = "text,pdf,tools"
	return req, err
}

// Only the two synthetic input shapes created by input are in scope.
func freeze(provider string, e *p.PromptExecution) (snapshot, error) {
	profile := p.CapabilityProfile{Identity: p.ProfileIdentity{Provider: provider, Endpoint: endpoint}, Provenance: "offline experiment", Capabilities: map[string]p.CapabilitySupport{p.CapabilityTools: p.CapabilitySupported}}
	switch provider {
	case "gemini":
		profile.Identity.Model = "gemini-2.5-flash"
		profile.InputMIME = []string{"image/png"}
		a := &imageAdapter{Adapter: gemini.New(gemini.WithModel(profile.Identity.Model), gemini.WithProfiles(endpoint, profile))}
		prepared, err := adapter.Prepare(a, e, "")
		if err != nil {
			return snapshot{}, err
		}
		a.frozen.profile = prepared.Diagnostics().Profile
		return a.frozen, nil
	case "anthropic":
		profile.Identity.Model = "claude-sonnet-4-5-20250929"
		profile.InputMIME = []string{"application/pdf"}
		a := &pdfAdapter{Adapter: anthropic.New(anthropic.WithModel(profile.Identity.Model), anthropic.WithProfiles(endpoint, profile))}
		prepared, err := adapter.Prepare(a, e, "")
		if err != nil {
			return snapshot{}, err
		}
		a.frozen.profile = prepared.Diagnostics().Profile
		return a.frozen, nil
	default:
		return snapshot{}, errors.New("unsupported fixture")
	}
}

type estimate struct {
	tokens      int
	parts       string
	approximate bool
}
type permission struct {
	allow       bool
	destination p.ProfileIdentity
	maxBytes    int
}

func (s snapshot) CountInput(ctx context.Context, grant permission, transport *replay) (estimate, error) {
	if err := ctx.Err(); err != nil {
		return estimate{}, err
	}
	if !grant.allow || s.profile != grant.destination || s.profile.Endpoint != endpoint || s.body == "" || len(s.body) > grant.maxBytes {
		return estimate{}, errors.New("count not authorized")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.profile.Endpoint+s.path, strings.NewReader(s.body))
	if err != nil {
		return estimate{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return estimate{}, err
	}
	defer resp.Body.Close()
	field := "totalTokens"
	if s.profile.Provider == "anthropic" {
		field = "input_tokens"
	}
	var result map[string]*int
	wire, err := io.ReadAll(resp.Body)
	if err != nil {
		return estimate{}, err
	}
	if !json.RawMessage(wire).IsValid() {
		return estimate{}, errors.New("invalid count response")
	}
	if err = json.Unmarshal(wire, &result); err != nil {
		return estimate{}, err
	}
	if err = ctx.Err(); err != nil {
		return estimate{}, err
	}
	if result[field] == nil || *result[field] < 0 {
		return estimate{}, errors.New("unknown count")
	}
	return estimate{*result[field], s.parts, true}, nil
}

func TestDisclosure(t *testing.T) {
	for _, provider := range []string{"gemini", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			// Arrange.
			e := input(provider, 300)
			original := e.Messages[0].Content[1].(p.MediaPart)
			encoded := base64.StdEncoding.EncodeToString(original.Data)
			s, err := freeze(provider, e)
			require.NoError(t, err)
			original.Data[0] = '!'
			e.Messages[0].Content = nil
			if len(e.Tools) > 0 {
				e.Tools[0].Name = "changed"
			}
			for _, name := range []string{"deny", "endpoint", "model", "bytes", "already canceled", "in flight", "equal", "larger", "duplicate", "tail", "unknown"} {
				t.Run(name, func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					grant := permission{true, s.profile, len(s.body)}
					r := &replay{response: `{"totalTokens":300,"input_tokens":300}`}
					calls := 0
					switch name {
					case "deny":
						grant.allow = false
					case "endpoint":
						grant.destination.Endpoint += "/other"
					case "model":
						grant.destination.Model += "other"
					case "bytes":
						grant.maxBytes--
					case "already canceled":
						cancel()
					case "in flight":
						r.cancel = cancel
						calls = 1
					case "larger":
						grant.maxBytes++
						calls = 1
					case "equal":
						calls = 1
					case "duplicate":
						r.response = `{"totalTokens":301,"totalTokens":0,"input_tokens":301,"input_tokens":0}`
						calls = 1
					case "tail":
						r.response += "!"
						calls = 1
					case "unknown":
						r.response = "{}"
						calls = 1
					}
					// Act.
					got, err := s.CountInput(ctx, grant, r)
					// Assert.
					require.Len(t, r.paths, calls)
					require.Equal(t, 1, s.translations)
					if name == "already canceled" || name == "in flight" {
						require.ErrorIs(t, err, context.Canceled)
					}
					if name != "equal" && name != "larger" {
						require.Error(t, err)
						require.Zero(t, got)
						return
					}
					require.NoError(t, err)
					require.Equal(t, 300, got.tokens)
					require.True(t, got.approximate)
					require.Contains(t, r.bodies[0], encoded)
					require.Contains(t, r.bodies[0], strings.Repeat("x", 132))
					if provider == "anthropic" {
						require.Equal(t, "POST "+endpoint+"/v1/messages/count_tokens", r.paths[0])
						require.Contains(t, r.bodies[0], `"name":"review"`)
						require.Contains(t, r.bodies[0], `"application/pdf"`)
						require.Equal(t, "text,pdf,tools", got.parts)
					} else {
						require.Equal(t, "POST "+endpoint+"/v1beta/models/gemini-2.5-flash:countTokens", r.paths[0])
						require.Contains(t, r.bodies[0], `"image/png"`)
						require.Equal(t, "text,image", got.parts)
					}
				})
			}
		})
	}
}

func TestCountInput(t *testing.T) {
	for _, provider := range []string{"gemini", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			// Arrange.
			rows := fixture[[]countRow](t, "counts")
			var m measurements
			field := "totalTokens"
			if provider == "anthropic" {
				field = "input_tokens"
			}
			// Act.
			for _, row := range rows {
				s, err := freeze(provider, input(provider, row.Local))
				require.NoError(t, err)
				r := &replay{response: fmt.Sprintf(`{"%s":%d}`, field, row.Count)}
				start := time.Now()
				n, err := s.CountInput(t.Context(), permission{true, s.profile, 4096}, r)
				m.elapsed = append(m.elapsed, time.Since(start))
				require.NoError(t, err)
				require.Len(t, r.bodies, 1)
				require.Equal(t, row.Count, n.tokens)
				m.bytes += len(r.bodies[0])
				m.tokens(row.Usage, n.tokens)
			}
			// Assert.
			require.Equal(t, []int{0, 0, 1, 1, 3}, []int{m.admitted, m.rejected, m.missing, m.absolute, m.known})
			policy := limits{maxMicroUSD: 1000, maxP95: 250 * time.Millisecond, maxFalseAdmits: 1}
			require.False(t, policy.accepts(measurements{admitted: 1, rejected: 1}, m, nil))
			m.report(t, provider+" count")
		})
	}
}
