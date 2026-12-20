package hostdispatch

import (
	"crypto/sha256"
	"errors"
	"mime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/skosovsky/contexty"
	"github.com/skosovsky/contexty/integration/chat"

	"github.com/skosovsky/prompty"
)

// HistoryProof belongs to the trusted host checkpoint. This example
// restores the exact ordered segment, including unsigned tool identities.
type HistoryProof struct {
	Destination prompty.ProfileIdentity
	Mandatory   []string
	Digest      [sha256.Size]byte
}

func historyDigest(mapper chat.Mapper, messages []contexty.Message) ([sha256.Size]byte, error) {
	raw, err := contexty.MarshalMessages(messages, contexty.MessageCodec{Extensions: mapper.Codec.Extensions})
	if err != nil {
		return [sha256.Size]byte{}, errors.Join(ErrProjection, err)
	}
	return sha256.Sum256(raw), nil
}

// ImportHistory applies this host's text, image and tool policy before chat
// serializes metadata. Persist the returned proof outside the history.
func ImportHistory(
	mapper chat.Mapper,
	records []chat.Record,
	now time.Time,
) ([]contexty.Message, *HistoryProof, error) {
	for _, record := range records {
		if !utf8.ValidString(record.ID) || !allowedHistory(record.Message) {
			return nil, nil, ErrProjection
		}
	}
	messages, mandatory, err := mapper.Import(records, now)
	if err != nil {
		return nil, nil, errors.Join(ErrProjection, err)
	}
	digest, err := historyDigest(mapper, messages)
	if err != nil {
		return nil, nil, err
	}
	return messages, &HistoryProof{Destination: mapper.Destination, Mandatory: mandatory, Digest: digest}, nil
}

// ExportHistory requires the same profile and the original proof.
func ExportHistory(
	mapper chat.Mapper,
	messages []contexty.Message,
	proof *HistoryProof,
	now time.Time,
) ([]chat.Record, error) {
	for _, message := range messages {
		if message.ID == "" || !utf8.ValidString(message.ID) || message.Annotations != (contexty.Annotations{}) {
			return nil, ErrProjection
		}
		for _, part := range message.Parts {
			if call, ok := part.(contexty.ToolCallPart); ok &&
				(call.ArgumentsBlob != nil || !utf8.Valid(call.Arguments.Data)) {
				return nil, ErrProjection
			}
		}
	}
	if proof == nil || proof.Destination != mapper.Destination {
		return nil, ErrProjection
	}
	records, err := mapper.Export(messages, proof.Mandatory, now)
	if err != nil {
		return nil, errors.Join(ErrProjection, err)
	}
	for _, record := range records {
		if !allowedHistory(record.Message) {
			return nil, ErrProjection
		}
	}
	digest, err := historyDigest(mapper, messages)
	if err != nil || digest != proof.Digest {
		return nil, errors.Join(ErrProjection, err)
	}
	return records, nil
}

func allowedHistory(message prompty.ChatMessage) bool {
	if message.Provenance != nil || len(message.Metadata) != 0 || message.LayerKind != "" || len(message.Content) == 0 {
		return false
	}
	for _, part := range message.Content {
		if !allowedPart(part) {
			return false
		}
	}
	return true
}

func allowedPart(part prompty.ContentPart) bool {
	switch v := part.(type) {
	case prompty.TextPart:
		return utf8.ValidString(v.Text)
	case prompty.MediaPart:
		if v.MediaType != "image" || !utf8.ValidString(v.URL) {
			return false
		}
		if v.URL != "" {
			return v.MIMEType == "" && len(v.Data) == 0
		}
		typ, _, err := mime.ParseMediaType(v.MIMEType)
		return err == nil && len(v.Data) > 0 && strings.HasPrefix(typ, "image/")
	case prompty.ToolCallPart:
		if strings.TrimSpace(v.ID) == "" || strings.TrimSpace(v.Name) == "" || !utf8.ValidString(v.ID) ||
			!utf8.ValidString(v.Name) ||
			!utf8.ValidString(v.Args) {
			return false
		}
		_, err := prompty.JSONDocumentAsMap(prompty.JSONDocument(v.Args))
		return err == nil
	case prompty.ToolResultPart:
		if strings.TrimSpace(v.ToolCallID) == "" || strings.TrimSpace(v.Name) == "" ||
			!utf8.ValidString(v.ToolCallID) ||
			!utf8.ValidString(v.Name) ||
			len(v.Content) != 1 {
			return false
		}
		text, ok := v.Content[0].(prompty.TextPart)
		return ok && utf8.ValidString(text.Text)
	default:
		return false
	}
}
