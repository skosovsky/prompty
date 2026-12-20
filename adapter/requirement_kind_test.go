package adapter

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestProfileCheckKinds(t *testing.T) {
	t.Parallel()
	for _, supported := range []bool{true, false} {
		t.Run(map[bool]string{true: "allowed", false: "denied"}[supported], func(t *testing.T) {
			t.Parallel()
			// Arrange
			desc := fixtureDescriptor()
			desc.StructuredOutputMIME = "application/json"
			p := &desc.Profiles[0]
			p.Capabilities["model_options"] = prompty.CapabilitySupported
			p.Capabilities["output_mime:application/json"] = prompty.CapabilitySupported
			p.ModelOptionsSchema = prompty.JSONDocument("false")
			if supported {
				p.OutputMIME = []string{desc.StructuredOutputMIME}
				p.ModelOptionsSchema = prompty.JSONDocument("true")
			}
			e := prompty.SimplePrompt("private-check-marker")
			e.Requirements.Capabilities = []string{"model_options", "output_mime:application/json"}
			e.ResponseFormat = &prompty.SchemaDefinition{Name: "obj", Schema: prompty.JSONDocument(`{"type":"object"}`)}
			// Act
			report, err := Preflight(desc, e, "", false)
			data, marshalErr := json.Marshal(report)
			// Assert
			if supported {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrUnsupportedCapability)
			}
			require.NoError(t, marshalErr)
			require.NotContains(t, string(data), "private-check-marker")
			var out struct {
				Checks []struct {
					Requirement string `json:"requirement"`
					Kind        string `json:"kind"`
					Status      string `json:"status"`
				} `json:"checks"`
			}
			require.NoError(t, json.Unmarshal(data, &out))
			got := map[string]string{}
			for _, check := range out.Checks {
				got[check.Kind+"/"+check.Requirement] = check.Status
			}
			status := map[bool]string{true: "supported", false: "unsupported"}[supported]
			require.Equal(t, "supported", got["/model_options"])
			require.Equal(t, "supported", got["/output_mime:application/json"])
			require.Equal(t, status, got["model_options/model_options"])
			require.Equal(t, status, got["mime/output_mime:application/json"])
		})
	}
}
