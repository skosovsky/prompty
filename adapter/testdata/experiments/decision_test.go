package experiments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	oa "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai/interactions"
	gd "google.golang.org/genai/interactions/models/decisions"
	"google.golang.org/genai/interactions/models/operations"
)

var protocol = errors.New("invalid decision response")

// Application types need no SDK or serialization tags.
type question struct{ id, prompt string }

var review = question{"review", "Does this document require manual review?"}

type assessment struct {
	Probability *float64
	Category    *string
	Severity    *float64
	Blocked     json.RawMessage
	Refused     map[string]bool
	Raw         map[string]json.RawMessage
}

func (a assessment) route(policy limits) (manual, available bool) {
	if a.Blocked != nil || len(a.Refused) > 0 || a.Probability == nil || a.Category == nil || a.Severity == nil {
		return false, false
	}
	return *a.Probability >= policy.reviewAt, true
}

func openAI(ctx context.Context, text string, r *replay) (assessment, error) {
	if err := ctx.Err(); err != nil {
		return assessment{}, err
	}
	client := oa.NewDecisionService(option.WithHTTPClient(&http.Client{Transport: r}), option.WithMaxRetries(0), option.WithBaseURL(endpoint+"/v1"), option.WithAPIKey("fixture"))
	choice := func(value string) oa.DecisionNewParamsQuestionChoiceChoice {
		return oa.DecisionNewParamsQuestionChoiceChoice{Value: oa.DecisionNewParamsQuestionChoiceChoiceValueUnion{OfString: oa.String(value)}}
	}
	res, err := client.New(ctx, oa.DecisionNewParams{
		Model: "gpt-6-luna", Input: oa.DecisionNewParamsInputUnion{OfString: oa.String(text)},
		Questions: []oa.DecisionNewParamsQuestionUnion{
			{OfPredicate: &oa.DecisionNewParamsQuestionPredicate{Name: oa.String(review.id), Instructions: oa.DecisionNewParamsQuestionPredicateInstructionsUnion{OfString: oa.String(review.prompt)}}},
			{OfChoice: &oa.DecisionNewParamsQuestionChoice{Name: oa.String("kind"), Instructions: oa.DecisionNewParamsQuestionChoiceInstructionsUnion{OfString: oa.String("Document class")}, Choices: []oa.DecisionNewParamsQuestionChoiceChoice{choice("invoice"), choice("other")}}},
			{OfScore: &oa.DecisionNewParamsQuestionScore{Name: oa.String("severity"), Instructions: oa.DecisionNewParamsQuestionScoreInstructionsUnion{OfString: oa.String("Severity")}, Levels: []oa.DecisionNewParamsQuestionScoreLevel{{Label: "low"}, {Label: "high"}}}},
		},
	})
	if ctx.Err() != nil {
		return assessment{}, ctx.Err()
	}
	if err != nil {
		// The replay always delivers HTTP 200 unless canceled.
		return assessment{}, errors.Join(protocol, err)
	}
	if res == nil || res.Model != "gpt-6-luna" || !json.RawMessage(r.response).IsValid() {
		return assessment{}, protocol
	}
	raw := make(map[string]json.RawMessage)
	for _, answer := range res.Answers {
		if answer.Name == "" || raw[answer.Name] != nil {
			return assessment{}, protocol
		}
		raw[answer.Name] = json.RawMessage(answer.RawJSON())
	}
	return project(raw, "predicate", "probability")
}

func geminiDecision(ctx context.Context, text string, r *replay) (assessment, error) {
	if err := ctx.Err(); err != nil {
		return assessment{}, err
	}
	// A separate client. The generation adapter and its endpoint are untouched.
	client := interactions.New(interactions.WithClient(&http.Client{Transport: r}), interactions.WithServerURL(endpoint), interactions.WithAPIVersion("v1beta"))
	res, err := client.Decisions.Create(ctx, operations.CreateDecisionRequest{Body: gd.CreateDecisionRequest{
		Model: "gemini-decision-2", Input: gd.NewInput(text), Questions: map[string]gd.Question{
			review.id:  gd.NewQuestion(gd.NoulQuestion{Instructions: gd.NewNoulQuestionInstructions(review.prompt)}),
			"kind":     gd.NewQuestion(gd.ChoiceQuestion{Instructions: gd.NewChoiceQuestionInstructions("Document class"), Criteria: map[string]string{"invoice": "Invoice", "other": "Other"}}),
			"severity": gd.NewQuestion(gd.ScoreQuestion{Instructions: gd.NewScoreQuestionInstructions("Severity"), Criteria: []string{"low", "high"}}),
		},
	}})
	if ctx.Err() != nil {
		return assessment{}, ctx.Err()
	}
	if err != nil {
		// The replay always delivers HTTP 200 unless canceled.
		return assessment{}, errors.Join(protocol, err)
	}
	result := res.GetCreateDecisionResponse()
	if result == nil || !json.RawMessage(r.response).IsValid() {
		return assessment{}, protocol
	}
	// The typed SDK map loses duplicate names and numeric field presence.
	var envelope map[string]json.RawMessage
	if json.Unmarshal([]byte(r.response), &envelope) != nil {
		return assessment{}, protocol
	}
	var answers map[string]json.RawMessage
	if raw, ok := envelope["answers"]; ok && json.Unmarshal(raw, &answers) != nil {
		return assessment{}, protocol
	}
	if len(answers) != len(result.Answers) {
		return assessment{}, protocol
	}
	if reason := result.PromptFeedback.GetBlockReason(); reason != nil {
		feedback := envelope["prompt_feedback"]
		var details map[string]json.RawMessage
		var code string
		if !reason.IsExact() || len(answers) != 0 || json.Unmarshal(feedback, &details) != nil || json.Unmarshal(details["block_reason"], &code) != nil || code != string(*reason) {
			return assessment{}, protocol
		}
		return assessment{Blocked: feedback}, nil
	}
	for id, answer := range result.Answers {
		if answer.IsUnknown() || answers[id] == nil {
			return assessment{}, protocol
		}
	}
	return project(answers, "noul", "noul")
}

// The two fixtures have exactly two named choices and two ordered levels.
func validEvidence(obj map[string]json.RawMessage, kind string, gemini bool, a assessment) bool {
	closeTo := func(x, y float64) bool { return math.Abs(x-y) < 1e-6 }
	if kind == "predicate" {
		return true
	}
	var confidence *float64
	if json.Unmarshal(obj["confidence"], &confidence) != nil || confidence == nil || *confidence < 0 || *confidence > 1 {
		return false
	}
	if kind == "noul" {
		return closeTo(*confidence, math.Max(*a.Probability, 1-*a.Probability))
	}
	keys := [2]string{"invoice", "other"}
	if kind == "score" {
		keys = [2]string{"0", "1"}
	}
	var probs map[string]*float64
	if gemini {
		if json.Unmarshal(obj["probabilities"], &probs) != nil {
			return false
		}
		if kind == "score" {
			var legend map[string]string
			if json.Unmarshal(obj["legend"], &legend) != nil || len(legend) != 2 || legend["0"] != "low" || legend["1"] != "high" {
				return false
			}
		}
	} else {
		var pairs []map[string]json.RawMessage
		if json.Unmarshal(obj["probabilities"], &pairs) != nil || len(pairs) != 2 {
			return false
		}
		probs = map[string]*float64{}
		for _, pair := range pairs {
			key := string(pair["value"])
			if kind == "choice" {
				if len(pair) != 2 || json.Unmarshal(pair["value"], &key) != nil {
					return false
				}
			} else {
				var label string
				if len(pair) != 3 || json.Unmarshal(pair["label"], &label) != nil || (key != "0" || label != "low") && (key != "1" || label != "high") {
					return false
				}
			}
			var probability *float64
			if json.Unmarshal(pair["probability"], &probability) != nil {
				return false
			}
			probs[key] = probability
		}
	}
	x, y := probs[keys[0]], probs[keys[1]]
	if len(probs) != 2 || x == nil || y == nil || *x < 0 || *y < 0 || *x > 1 || *y > 1 || !closeTo(*x+*y, 1) {
		return false
	}
	if kind == "score" {
		return closeTo(*a.Severity, *y)
	}
	best := math.Max(*x, *y)
	return *probs[*a.Category] == best && closeTo(*confidence, best)
}

func project(raw map[string]json.RawMessage, predicate, field string) (assessment, error) {
	if len(raw) != 3 {
		return assessment{}, protocol
	}
	a := assessment{Raw: raw, Refused: map[string]bool{}}
	for id, want := range map[string]string{review.id: predicate, "kind": "choice", "severity": "score"} {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw[id], &obj) != nil {
			return assessment{}, protocol
		}
		var kind string
		if json.Unmarshal(obj["type"], &kind) != nil {
			return assessment{}, protocol
		}
		if predicate == "predicate" {
			var name string
			if json.Unmarshal(obj["name"], &name) != nil || name != id {
				return assessment{}, protocol
			}
		}
		if kind == "refusal" && predicate == "predicate" {
			if len(obj) != 2 {
				return assessment{}, protocol
			}
			a.Refused[id] = true
			continue
		}
		if kind != want {
			return assessment{}, protocol
		}
		switch id {
		case review.id:
			if json.Unmarshal(obj[field], &a.Probability) != nil || a.Probability == nil || *a.Probability < 0 || *a.Probability > 1 {
				return assessment{}, protocol
			}
		case "kind":
			if json.Unmarshal(obj["choice"], &a.Category) != nil || a.Category == nil || (*a.Category != "invoice" && *a.Category != "other") {
				return assessment{}, protocol
			}
		case "severity":
			if json.Unmarshal(obj["score"], &a.Severity) != nil || a.Severity == nil || *a.Severity < 0 || *a.Severity > 1 {
				return assessment{}, protocol
			}
		}
		if !validEvidence(obj, kind, predicate == "noul", a) {
			return assessment{}, protocol
		}
	}
	return a, nil
}

type classifier struct {
	name, path string
	limits     limits
	ask        func(context.Context, string, *replay) (assessment, error)
}

func classifiers() []classifier {
	return []classifier{
		{"openai", "/v1/decisions", limits{1000, 250 * time.Millisecond, 0, 0.80}, openAI},
		{"gemini", "/v1beta/decisions", limits{1000, 250 * time.Millisecond, 0, 0.65}, geminiDecision},
	}
}

func TestNamedAnswers(t *testing.T) {
	for _, c := range classifiers() {
		t.Run(c.name, func(t *testing.T) {
			// Arrange.
			data, err := os.ReadFile(c.name + ".json")
			require.NoError(t, err)
			r := &replay{response: string(data)}
			// Act.
			a, err := c.ask(t.Context(), "Invoice", r)
			// Assert.
			require.NoError(t, err)
			require.Equal(t, []string{"POST " + endpoint + c.path}, r.paths)
			for _, label := range []string{"review", "kind", "severity", review.prompt, "Invoice"} {
				require.Contains(t, r.bodies[0], label)
			}
			require.Contains(t, r.bodies[0], map[string]string{"openai": "gpt-6-luna", "gemini": "gemini-decision-2"}[c.name])
			require.Equal(t, 0.0, *a.Probability)
			require.Equal(t, "invoice", *a.Category)
			require.Equal(t, 0.75, *a.Severity)
			require.Contains(t, string(a.Raw["severity"]), "probabilities")
			require.Empty(t, a.Refused)
		})
	}
}

func TestRouting(t *testing.T) {
	for _, c := range classifiers() {
		t.Run(c.name, func(t *testing.T) {
			// Arrange.
			rows := fixture[[]document](t, "intake")
			template, err := os.ReadFile(c.name + ".json")
			require.NoError(t, err)
			var m measurements
			// Act.
			for _, row := range rows {
				response := string(template)
				if c.name == "openai" {
					response = strings.Replace(response, `"probability":0}`, fmt.Sprintf(`"probability":%g}`, *row.OpenAI), 1)
				} else {
					x := *row.Gemini
					response = strings.Replace(response, `"noul":0,"confidence":1`, fmt.Sprintf(`"noul":%g,"confidence":%g`, x, math.Max(x, 1-x)), 1)
				}
				r := &replay{response: response}
				start := time.Now()
				a, err := c.ask(t.Context(), row.Text, r)
				manual, ok := a.route(c.limits)
				m.elapsed = append(m.elapsed, time.Since(start))
				require.NoError(t, err)
				require.Len(t, r.bodies, 1)
				require.Contains(t, r.bodies[0], row.Text)
				want := row.OpenAI
				if c.name == "gemini" {
					want = row.Gemini
				}
				require.NotNil(t, want)
				require.Equal(t, *want, *a.Probability)
				require.Equal(t, *want >= c.limits.reviewAt, manual)
				m.bytes += len(r.bodies[0])
				if !ok {
					m.missing++
					continue
				}
				m.route(row.Manual, manual)
			}
			// Assert.
			require.Zero(t, m.admitted)
			require.Zero(t, m.missing)
			expected := map[string]int{"openai": 0, "gemini": 1}
			require.Equal(t, expected[c.name], m.rejected)
			require.False(t, c.limits.accepts(measurements{rejected: 1}, m, nil))
			m.report(t, c.name+" decisions")
		})
	}
}

// Malformed cases start from the exact valid SDK transcript. A refusal
// belongs to one OpenAI question and does not discard other answers.
func TestDecisionFailures(t *testing.T) {
	for _, c := range classifiers() {
		template, err := os.ReadFile(c.name + ".json")
		require.NoError(t, err)
		original := string(template)
		type change struct{ name, from, to string }
		cases := []change{
			{"case", `"probability":0.75`, `"Probability":0.75`},
			{"case alias", `"probability":0.9`, `"probability":0.1,"Probability":0.9`},
			{"missing choice", `,"probability":0.9`, ""},
			{"missing score", `,"probability":0.75`, ""},
			{"wrong value", `"probability":0}`, `"probability":"0"}`},
			{"absent", `"name":"review",`, ""},
			{"foreign", `"name":"review"`, `"name":"unasked"`},
			{"duplicate", `"name":"review"`, `"name":"kind"`},
			{"wrong kind", `"type":"predicate"`, `"type":"score"`},
			{"missing probability", `,"probability":0}`, "}"},
			{"null", `"probability":0}`, `"probability":null}`},
			{"probability range", `"probability":0}`, `"probability":1.01}`},
			{"refusal", `"type":"predicate","probability":0`, `"type":"refusal"`},
		}
		if c.name == "gemini" {
			cases = []change{
				{"noul confidence", `"confidence":1`, `"confidence":0.1`},
				{"missing choice", `"invoice":0.9,`, ""},
				{"missing score", `,"1":0.75`, ""},
				{"missing legend", `,"1":"high"`, ""},
				{"wrong value", `"noul":0`, `"noul":"invalid"`},
				{"absent", `"review":{"type":"noul","noul":0,"confidence":1},`, ""},
				{"foreign", `"review":`, `"unasked":`},
				{"duplicate", `"review":`, `"review":{"type":"noul","noul":1,"confidence":1},"review":`},
				{"wrong kind", `"type":"noul"`, `"type":"score"`},
				{"missing probability", `"noul":0,`, ""},
				{"null", `"noul":0`, `"noul":null`},
				{"probability range", `"noul":0`, `"noul":-0.01`},
			}
		}
		cases = append(cases, change{"choice mismatch", `"choice":"invoice"`, `"choice":"other"`}, change{"confidence mismatch", `"confidence":0.9`, `"confidence":0.1`}, change{"score mismatch", `"score":0.75`, `"score":0.15`})
		cases = append(cases, change{"missing confidence", `,"confidence":0.75`, ""}, change{"null confidence", `"confidence":0.9`, `"confidence":null`}, change{"missing distribution", `"probabilities":`, `"unknown":`}, change{"invalid score", `"score":0.75`, `"score":"x"`})
		for _, tc := range cases {
			t.Run(c.name+"/"+tc.name, func(t *testing.T) {
				// Arrange.
				r := &replay{response: strings.Replace(original, tc.from, tc.to, 1)}
				require.NotEqual(t, original, r.response)
				// Act.
				a, err := c.ask(t.Context(), "Invoice", r)
				_, available := a.route(c.limits)
				// Assert.
				require.Len(t, r.paths, 1)
				require.False(t, available)
				if tc.name == "refusal" {
					require.NoError(t, err)
					require.Equal(t, map[string]bool{"review": true}, a.Refused)
					require.Nil(t, a.Probability)
					require.Equal(t, "invoice", *a.Category)
					require.Equal(t, 0.75, *a.Severity)
				} else {
					require.ErrorIs(t, err, protocol)
					require.Zero(t, a)
				}
			})
		}
	}
}

func TestCanceledDecisions(t *testing.T) {
	for _, c := range classifiers() {
		for _, when := range []string{"before", "during"} {
			t.Run(c.name+"/"+when, func(t *testing.T) {
				// Arrange.
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				r := &replay{}
				calls := 0
				if when == "before" {
					cancel()
				} else {
					r.cancel = cancel
					calls = 1
				}
				// Act.
				a, err := c.ask(ctx, "Invoice", r)
				// Assert.
				require.Len(t, r.paths, calls)
				require.ErrorIs(t, err, context.Canceled)
				require.Zero(t, a)
			})
		}
	}
}

func TestBlockedInput(t *testing.T) {
	// Arrange.
	r := &replay{response: `{"prompt_feedback":{"block_reason":"safety","block_reason_message":"blocked"}}`}
	// Act.
	a, err := geminiDecision(t.Context(), "Invoice", r)
	_, available := a.route(limits{})
	// Assert.
	require.NoError(t, err)
	require.False(t, available)
	require.Empty(t, a.Refused)
	require.Contains(t, string(a.Blocked), `"safety"`)
	require.Contains(t, string(a.Blocked), `"blocked"`)

}
