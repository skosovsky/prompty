package openai

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	wireName         = "name"
	wireStatus       = "status"
	wireModel        = "model"
	wireContent      = "content"
	wireArguments    = "arguments"
	citationFileID   = "file_id"
	citationFilename = "filename"
)

// The response-level text field holds format configuration. Only message
// content and delta records carry the text string itself.
func validResponseObject(source json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(source, &fields) != nil || fields == nil || !exactResponseKeys(fields) {
		return false
	}
	for _, key := range []string{"id", wireModel, wireStatus} {
		if v, ok := fields[key]; ok && !responseSSEString(v) {
			return false
		}
	}
	var status string
	_ = json.Unmarshal(fields[wireStatus], &status)
	if status == "completed" &&
		(nonNull(fields["error"]) || nonNull(fields["incomplete_details"])) {
		return false
	}
	if config := fields[wireText]; nonNull(config) && config[0] != '{' {
		return false
	}
	if raw, ok := fields[wireOutput]; ok {
		var records []json.RawMessage
		if json.Unmarshal(raw, &records) != nil || records == nil {
			return false
		}
		for _, record := range records {
			if !validResponseRecord(record) {
				return false
			}
		}
	}
	return true
}

func nonNull(value json.RawMessage) bool { return len(value) != 0 && string(value) != jsonNullPhase }

func validResponseAnnotations(fields map[string]json.RawMessage) bool {
	raw, ok := fields["annotations"]
	if !ok {
		return true
	}
	var annotations []map[string]json.RawMessage
	if json.Unmarshal(raw, &annotations) != nil || annotations == nil {
		return false
	}
	var text string
	_ = json.Unmarshal(fields[wireText], &text)
	size := utf8.RuneCountInString(text)
	for _, annotation := range annotations {
		if !exactResponseKeys(annotation) || !validResponseAnnotation(annotation, size) {
			return false
		}
	}
	return true
}

func validResponseAnnotation(fields map[string]json.RawMessage, size int) bool {
	var kind string
	if json.Unmarshal(fields[wireType], &kind) != nil {
		return false
	}
	var names []string
	switch kind {
	case "url_citation":
		var link string
		if json.Unmarshal(fields["url"], &link) != nil || strings.ContainsAny(link, " \t\n\r") {
			return false
		}
		if _, err := url.PathUnescape(link); err != nil {
			return false
		}
		parsed, err := url.Parse(link)
		if err != nil || !parsed.IsAbs() ||
			((parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() == "") {
			return false
		}
		names = []string{"title"}
	case "container_file_citation":
		names = []string{"container_id", citationFileID, citationFilename}
	case "file_citation":
		names = []string{citationFileID, citationFilename}
	case "file_path":
		names = []string{citationFileID}
	default:
		return false
	}
	for _, name := range names {
		if !responseSSEString(fields[name]) {
			return false
		}
	}
	if kind == "file_path" || kind == "file_citation" {
		index, err := strconv.ParseInt(string(fields["index"]), 10, 64)
		return err == nil && index >= 0 && index <= int64(size)
	}
	start, startErr := strconv.ParseInt(string(fields["start_index"]), 10, 64)
	end, endErr := strconv.ParseInt(string(fields["end_index"]), 10, 64)
	return startErr == nil && endErr == nil && start >= 0 && end >= start && end <= int64(size)
}

// Reject ambiguous spellings of consumed fields. Unknown extensions retain
// their exact names and values in the original record.
func exactResponseKeys(fields map[string]json.RawMessage) bool {
	for key := range fields {
		switch strings.ToLower(key) {
		case "phase", "id", "type", "role", wireContent, "text", "refusal", wireStatus, wireModel, "output", "summary",
			"response", "item", "part", "item_id", "output_index", "content_index", "annotation_index", "summary_index",
			"sequence_number", "annotations", "annotation", "delta", "error", "incomplete_details", "usage",
			wireArguments, "call_id", wireName, "encrypted_content", "url", "index", "start_index", "end_index":
			if key != strings.ToLower(key) {
				return false
			}
		}
	}
	return true
}
