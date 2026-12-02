package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// maxOutputChars caps the text of one tool result so that a huge listing
// does not flood the agent's context.
const maxOutputChars = 100_000

const redacted = "[redacted]"

// secretKeys are JSON object keys whose values are credentials. They are
// redacted in every tool result, so that data read from the account (which
// may be attacker-influenced) cannot be used to exfiltrate them.
var secretKeys = map[string]bool{
	"password": true, "passcode": true, "secret": true, "secret_key": true,
	"private_key": true, "privatekey": true, "signing_key": true,
	"streamkey": true, "stream_key": true, "srt_link": true,
	"token": true, "authorization": true,
}

// secretSuffixes catch variants such as default_password, s3_secret_key,
// recaptcha_v3_secret and live_passcode.
var secretSuffixes = []string{"_password", "_passcode", "_secret", "_secret_key", "_private_key"}

func isSecretKey(k string, live bool) bool {
	k = strings.ToLower(k)
	if secretKeys[k] {
		return true
	}
	// In the Live API "key" is the stream publish key or the signing key.
	// Elsewhere it is public (SSH public key, S3 object key).
	if live && k == "key" {
		return true
	}
	for _, s := range secretSuffixes {
		if strings.HasSuffix(k, s) {
			return true
		}
	}
	return false
}

// redactJSON decodes v, replaces credential values and re-encodes it
// compactly. Non-ASCII text stays readable (no \uXXXX escapes) and numbers
// keep their exact value.
func redactJSON(data []byte, live bool) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	v = redactValue(v, live)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func redactValue(v any, live bool) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if isSecretKey(k, live) && !isEmptyValue(val) {
				x[k] = redacted
				continue
			}
			x[k] = redactValue(val, live)
		}
	case []any:
		for i := range x {
			x[i] = redactValue(x[i], live)
		}
	}
	return v
}

func isEmptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return true // flags such as secrets_redacted are not secrets
	}
	return false
}

// scrubber removes the API token from any text before it leaves the server.
type scrubber struct{ token string }

func (s scrubber) scrub(text string) string {
	if len(s.token) < 8 { // too short to be a real token; avoid mangling text
		return text
	}
	text = strings.ReplaceAll(text, s.token, redacted)
	// The same token as a JSON string written by PHP, which escapes "/".
	if strings.Contains(s.token, "/") {
		text = strings.ReplaceAll(text, strings.ReplaceAll(s.token, "/", `\/`), redacted)
	}
	return text
}

// formatData renders an API result as compact JSON (or plain text).
func formatData(res *apiResult, live bool) (string, error) {
	if res.Data == nil {
		return res.Text, nil
	}
	out, err := redactJSON(res.Data, live)
	if err != nil {
		return "", fmt.Errorf("decoding the API answer: %w", err)
	}
	return string(out), nil
}

func capOutput(s string) string {
	if len(s) <= maxOutputChars {
		return s
	}
	return truncate(s, maxOutputChars) + fmt.Sprintf("\n[output truncated: %d of %d characters shown; narrow the request, e.g. ask for one item by id]", maxOutputChars, len(s))
}
