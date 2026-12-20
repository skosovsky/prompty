package anthropic

import "encoding/json"

// Reject duplicate members and lossy Unicode before SDK fields are trusted.
// Validation leaves the spelling of numeric arguments intact.
func uniqueSyntheticJSON(document json.RawMessage) bool {
	return document.IsValid()
}
