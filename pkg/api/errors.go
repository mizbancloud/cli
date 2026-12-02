package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/mizbancloud/cli/pkg/config"
)

// Error is a failed API call: a non-2xx status or a response with
// "success": false.
type Error struct {
	// StatusCode is the HTTP status of the response.
	StatusCode int
	// Message is the API's message (or the HTTP status text).
	Message string
	// Fields holds per-field validation messages from the "errors" member.
	// Messages that are not tied to a field use the key "".
	Fields map[string][]string
	// RetryAfter is the Retry-After header of a 429 response.
	RetryAfter string
}

func (e *Error) Error() string {
	var b strings.Builder
	switch e.StatusCode {
	case http.StatusUnauthorized:
		b.WriteString("authentication failed")
	case http.StatusForbidden:
		b.WriteString("permission denied")
	case http.StatusNotFound:
		b.WriteString("not found")
	case http.StatusTooManyRequests:
		b.WriteString("rate limited")
	default:
		b.WriteString("API error")
	}
	fmt.Fprintf(&b, " (HTTP %d)", e.StatusCode)
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}

	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, msg := range e.Fields[k] {
			if k == "" {
				fmt.Fprintf(&b, "\n  - %s", msg)
			} else {
				fmt.Fprintf(&b, "\n  - %s: %s", k, msg)
			}
		}
	}

	switch e.StatusCode {
	case http.StatusUnauthorized:
		b.WriteString("\nThe API token is missing, invalid or expired. Set " + config.EnvToken +
			" or run 'mizban login' with a token from the MizbanCloud panel.")
	case http.StatusForbidden:
		b.WriteString("\nThe API token is not allowed to do this. Read-only tokens cannot make changes; use a token with write access.")
	case http.StatusTooManyRequests:
		if e.RetryAfter != "" {
			b.WriteString("\nRetry after " + e.RetryAfter + " seconds.")
		} else {
			b.WriteString("\nWait a moment and retry.")
		}
	}
	return b.String()
}

// parseFieldErrors normalises the "errors" member, which may be an object of
// strings or string arrays, an array, or a single string.
func parseFieldErrors(raw json.RawMessage) map[string][]string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	out := map[string][]string{}

	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		for k, v := range obj {
			if msgs := messages(v); len(msgs) > 0 {
				out[k] = msgs
			}
		}
	} else if msgs := messages(raw); len(msgs) > 0 {
		out[""] = msgs
	}

	if len(out) == 0 {
		return nil
	}
	return out
}

// messages turns a JSON string, array or other value into a list of strings.
func messages(raw json.RawMessage) []string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		var out []string
		for _, item := range list {
			if s := rawText(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	if s := rawText(raw); s != "" {
		return []string{s}
	}
	return nil
}

// rawText returns a JSON string's value, or the compact JSON text of any
// other non-null value.
func rawText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var buf bytes.Buffer
	if json.Compact(&buf, raw) == nil {
		return buf.String()
	}
	return string(raw)
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	r := []rune(s)
	if len(r) > max {
		s = string(r[:max]) + "..."
	}
	return s
}
