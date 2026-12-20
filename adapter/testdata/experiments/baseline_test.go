package experiments

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	openai "github.com/openai/openai-go/v4"
	p "github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	"github.com/skosovsky/prompty/adapter/anthropic"
	"github.com/skosovsky/prompty/adapter/gemini"
	"github.com/stretchr/testify/require"
)

func input(provider string, estimated int) *p.PromptExecution {
	media := p.MediaPart{MediaType: "image", MIMEType: "image/png", Data: []byte("synthetic-image")}
	divisor := 4
	if provider == "anthropic" {
		divisor = 3
		media = p.MediaPart{MediaType: "document", MIMEType: "application/pdf", Data: []byte("%PDF-1.7\nsynthetic\n%%EOF")}
	}
	e := p.SimplePrompt(strings.Repeat("x", (estimated-256)*divisor))
	e.Messages[0].Content = append(e.Messages[0].Content, media)
	if provider == "anthropic" {
		e.Tools = []p.ToolDefinition{{Name: "review", Description: "Review document", Parameters: p.JSONDocument(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)}}
	}
	return e
}

func TestPresenceCounterexample(t *testing.T) {
	// Arrange.
	var zero, missing openai.DecisionAnswerUnion
	// Act.
	require.NoError(t, json.Unmarshal([]byte(`{"type":"predicate","name":"review","probability":0}`), &zero))
	require.NoError(t, json.Unmarshal([]byte(`{"type":"predicate","name":"review"}`), &missing))
	// Assert. Comparing scalar fields alone loses presence.
	require.Equal(t, zero.Probability, missing.Probability)
	require.True(t, zero.JSON.Probability.Valid())
	require.False(t, missing.JSON.Probability.Valid())
}

type countRow struct {
	Local, Count int
	Usage        *int
}

type document struct {
	Text           string
	Manual         bool
	Structured     json.RawMessage
	OpenAI, Gemini *float64
}

func fixture[T any](t *testing.T, name string) T {
	t.Helper()
	raw, err := os.ReadFile(name + ".json")
	require.NoError(t, err)
	var value T
	require.NoError(t, json.Unmarshal(raw, &value))
	return value
}

type measurements struct {
	admitted, rejected, missing, absolute, known, bytes int
	elapsed                                             []time.Duration
}

func (m *measurements) route(want, got bool) {
	if want && !got {
		m.admitted++
	}
	if !want && got {
		m.rejected++
	}
}

func (m *measurements) tokens(used *int, estimate int) {
	if used == nil {
		m.missing++
		return
	}
	m.known++
	m.absolute += max(*used-estimate, estimate-*used)
	m.route(*used > 300, estimate > 300)
}

func (m measurements) report(t *testing.T, name string) {
	t.Helper()
	require.NotEmpty(t, m.elapsed)
	slices.Sort(m.elapsed)
	p95 := m.elapsed[(95*len(m.elapsed)-1)/100]
	t.Logf("%s n=%d false_admit=%d false_reject=%d unknown=%d abs_sum=%d known_usage=%d bytes=%d local_p95=%s charge_usd=0 provider=NOT_RUN",
		name, len(m.elapsed), m.admitted, m.rejected, m.missing, m.absolute, m.known, m.bytes, p95)
}

func TestLocalEstimates(t *testing.T) {
	for _, provider := range []string{"anthropic", "gemini"} {
		t.Run(provider, func(t *testing.T) {
			// Arrange.
			var estimator adapter.TokenEstimator = gemini.New()
			if provider == "anthropic" {
				estimator = anthropic.New()
			}
			rows := fixture[[]countRow](t, "counts")
			var m measurements
			// Act.
			for _, r := range rows {
				e := input(provider, r.Local)
				start := time.Now()
				n, err := estimator.EstimateTokens(e)
				m.elapsed = append(m.elapsed, time.Since(start))
				require.NoError(t, err)
				require.Equal(t, r.Local, n)
				m.tokens(r.Usage, n)
			}
			// Assert.
			require.Equal(t, []int{1, 1, 1, 4, 3}, []int{m.admitted, m.rejected, m.missing, m.absolute, m.known})
			m.report(t, provider)
		})
	}
}

func TestSchemaBaseline(t *testing.T) {
	// Arrange.
	rows := fixture[[]document](t, "intake")
	schema := &p.SchemaDefinition{Schema: p.JSONDocument(`{"type":"object","additionalProperties":false,"required":["review"],"properties":{"review":{"type":"boolean"}}}`)}
	var m measurements
	// Act. Validate the recorded output before projecting the application flag.
	for _, r := range rows {
		start := time.Now()
		err := p.ValidateSchemaJSON(schema, p.JSONDocument(r.Structured))
		var dto struct{ Review bool }
		if err == nil {
			err = json.Unmarshal(r.Structured, &dto)
		}
		m.elapsed = append(m.elapsed, time.Since(start))
		if err != nil {
			m.missing++
			continue
		}
		m.route(r.Manual, dto.Review)
	}
	// Assert.
	require.Equal(t, []int{0, 1, 0}, []int{m.admitted, m.rejected, m.missing})
	require.Error(t, p.ValidateSchemaJSON(schema, p.JSONDocument(`{"review":null}`)))
	m.report(t, "structured")
}
