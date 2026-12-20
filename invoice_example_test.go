package prompty_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

// Invoice belongs to the application.
type Invoice struct {
	Amount int `json:"amount"`
}

var errNegative = errors.New("negative amount")

func (i Invoice) Validate() error {
	if i.Amount < 0 {
		return errNegative
	}
	return nil
}

type invoiceTransport struct {
	outcome prompty.Outcome
	body    string
}

func (f invoiceTransport) Execute(ctx context.Context, _ *prompty.PromptExecution) (*prompty.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &prompty.Response{Outcome: f.outcome, Content: []prompty.ContentPart{prompty.TextPart{Text: f.body}}}, nil
}

func ExampleGenerateStructured() {
	for _, client := range []invoiceTransport{
		{prompty.OutcomeRefusal, "denied"},
		{prompty.OutcomeCompleted, `{"amount":`},
		{prompty.OutcomeCompleted, `{"amount":"three"}`},
		{prompty.OutcomeCompleted, `{"amount":3}`},
	} {
		invoice, err := prompty.GenerateStructured[Invoice](context.Background(), client, "Read invoice")
		var outcome *prompty.OutcomeError
		switch {
		case errors.As(err, &outcome):
			fmt.Println(outcome.Outcome)
		case errors.Is(err, prompty.ErrSchemaJSONDecode):
			fmt.Println("invalid JSON")
		case errors.Is(err, prompty.ErrSchemaMismatch):
			fmt.Println("schema mismatch")
		case err != nil:
			panic(err)
		default:
			fmt.Println(invoice.Amount)
		}
	}
	// Output:
	// refusal
	// invalid JSON
	// schema mismatch
	// 3
}

func ExampleNewRenderPlanFromStruct() {
	ctx := context.Background()
	tpl, err := prompty.NewChatPromptTemplate(
		[]prompty.MessageTemplate{{Role: prompty.RoleUser, Content: prompty.TextContent("Invoice {{.Input.id}}")}},
	)
	if err != nil {
		panic(err)
	}
	plan, err := prompty.NewRenderPlanFromStruct(tpl, struct {
		ID int64 `prompt:"id"`
	}{9007199254740993})
	if err != nil {
		panic(err)
	}
	execution, err := plan.Execute(ctx)
	if err != nil {
		panic(err)
	}
	client := invoiceTransport{prompty.OutcomeCompleted, `{"amount":3}`}
	invoice, err := prompty.ExecuteWithStructuredOutput[Invoice](ctx, client, execution)
	if err != nil {
		panic(err)
	}
	fmt.Println(invoice.Amount)
	// Output: 3
}

type invoiceRecorder struct {
	received string
}

func (r *invoiceRecorder) Execute(ctx context.Context, execution *prompty.PromptExecution) (*prompty.Response, error) {
	text, err := execution.Text(true)
	if err != nil {
		return nil, err
	}
	r.received = text
	return invoiceTransport{prompty.OutcomeCompleted, `{"amount":-1}`}.Execute(ctx, execution)
}

func TestBYOT(t *testing.T) {
	t.Parallel()
	zero := 0.0
	for _, tc := range []struct {
		input any
		want  string
	}{
		{struct {
			ID int64 `prompt:"id"`
		}{9007199254740993}, "9007199254740993"},
		{struct {
			ID string `prompt:"id"`
		}{"h1"}, "h1"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			tpl, err := prompty.NewChatPromptTemplate(
				[]prompty.MessageTemplate{{Role: prompty.RoleUser, Content: prompty.TextContent("{{.Input.id}}")}},
				prompty.WithModelOptions(&prompty.ModelOptions{Model: "old"}),
				prompty.WithModelOptions(&prompty.ModelOptions{Temperature: &zero}),
			)
			require.NoError(t, err)
			plan, err := prompty.NewRenderPlanFromStruct(tpl, tc.input)
			require.NoError(t, err)
			// Act.
			first, err := plan.Execute(t.Context())
			require.NoError(t, err)
			second, err := plan.Execute(t.Context())
			require.NoError(t, err)
			transport := new(invoiceRecorder)
			result, validationErr := prompty.ExecuteWithStructuredOutput[Invoice](
				t.Context(),
				transport,
				first,
			)
			// Assert.
			require.Equal(t, tc.want, transport.received)
			require.Nil(t, result)
			require.ErrorIs(t, validationErr, errNegative)
			for _, exec := range []*prompty.PromptExecution{first, second} {
				text, textErr := exec.Text(true)
				require.NoError(t, textErr)
				require.Equal(t, tc.want, text)
				require.Equal(t, &prompty.ModelOptions{Temperature: &zero}, exec.ModelOptions)
			}
		})
	}
}
