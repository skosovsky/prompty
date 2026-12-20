// Command profile_diff evaluates fixed Chat scenarios against two host snapshots.
package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync/atomic"

	sdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	"github.com/skosovsky/prompty/adapter/openai"
)

const endpoint = "https://fixture.invalid/v1"

type denyTransport struct{ calls atomic.Int64 }

func (d *denyTransport) RoundTrip(*http.Request) (*http.Response, error) {
	d.calls.Add(1)
	return nil, errors.New("offline")
}

type snapshot struct {
	provider *openai.Adapter
	maximum  int64
}

var errProfile = errors.New("invalid offline profile set")

func load(path string, transport *denyTransport) (snapshot, error) {
	root, err := os.OpenRoot(".")
	if err != nil {
		return snapshot{}, errProfile
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(path)
	if err != nil {
		return snapshot{}, errProfile
	}
	return parseProfiles(raw, transport)
}

func parseProfiles(raw []byte, transport *denyTransport) (snapshot, error) {
	var profiles []prompty.CapabilityProfile
	if json.Unmarshal(raw, &profiles, json.RejectUnknownMembers(true)) != nil {
		return snapshot{}, errProfile
	}
	var maximum int64
	seen := make(map[prompty.ProfileIdentity]bool)
	for _, profile := range profiles {
		id := profile.Identity
		id.ModelFamily = ""
		if prompty.ValidateCapabilityProfile(profile) != nil || seen[id] {
			return snapshot{}, errProfile
		}
		seen[id] = true
		if id.Provider == "openai" && id.Endpoint == endpoint && id.Model == "target" {
			var schema struct {
				Properties struct {
					MaxTokens struct {
						Maximum int64 `json:"maximum"`
					} `json:"max_tokens"`
				} `json:"properties"`
			}
			if json.Unmarshal(profile.ModelOptionsSchema, &schema) != nil {
				return snapshot{}, errProfile
			}
			maximum = schema.Properties.MaxTokens.Maximum
		}
	}
	if maximum <= 0 {
		return snapshot{}, errProfile
	}
	client := sdk.NewClient(
		option.WithAPIKey("offline"),
		option.WithBaseURL(endpoint),
		option.WithHTTPClient(&http.Client{Transport: transport}),
	)
	return snapshot{
		provider: openai.New(openai.WithClient(&client), openai.WithProfiles(endpoint, profiles...)),
		maximum:  maximum,
	}, nil
}

type scenario struct {
	id     string
	tokens int64
	tools  bool
}

func (s snapshot) evaluate(c scenario) (string, string, error) {
	exec := prompty.SimplePrompt("PRIVATE_REQUEST_MARKER")
	exec.ModelOptions = new(prompty.ModelOptions)
	exec.ModelOptions.Model = "target"
	exec.ModelOptions.MaxTokens = &c.tokens
	if c.tools {
		exec.Requirements.Capabilities = []string{prompty.CapabilityTools}
	}
	prepared, err := adapter.Prepare(s.provider, exec, "")
	if err == nil {
		return prepared.Diagnostics().Snapshot, "allow", nil
	}
	if failure, ok := errors.AsType[*adapter.CapabilityError](err); ok {
		for _, check := range failure.Diagnostics.Checks {
			if check.Status == prompty.CapabilitySupported {
				continue
			}
			switch check.Requirement {
			case "model_options":
				if c.tokens > s.maximum {
					return failure.Diagnostics.Snapshot, "deny(max_tokens)", nil
				}
			case prompty.CapabilityTools:
				return failure.Diagnostics.Snapshot, "deny(chat_tools)", nil
			}
		}
	}
	return "", "", errProfile
}

func compare(out io.Writer, before, after string, transport *denyTransport) error {
	old, err := load(before, transport)
	if err != nil {
		return err
	}
	next, err := load(after, transport)
	if err != nil {
		return err
	}
	for _, c := range []scenario{{"budget-768", 768, false}, {"control-256", 256, false}, {"chat-tools", 256, true}} {
		a, x, oldErr := old.evaluate(c)
		b, y, newErr := next.evaluate(c)
		if oldErr != nil || newErr != nil || transport.calls.Load() != 0 {
			return errProfile
		}
		if _, err = fmt.Fprintf(
			out,
			"%s %s -> %s %s -> %s max_tokens=%d->%d\n",
			c.id,
			a,
			b,
			x,
			y,
			old.maximum,
			next.maximum,
		); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if len(os.Args) != 3 || compare(os.Stdout, os.Args[1], os.Args[2], new(denyTransport)) != nil {
		fmt.Fprintln(os.Stderr, "profile comparison failed")
		os.Exit(1)
	}
}
