package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultTimeout bounds every HTTP call to the MizbanCloud API.
	DefaultTimeout = 30 * time.Second
	// maxResponseBytes caps how much of an API answer is read.
	maxResponseBytes = 8 << 20
)

// errNoToken is returned by every tool when no API token is configured.
var errNoToken = errors.New("no MizbanCloud API token is configured. Ask the user to create an API token in the MizbanCloud panel " +
	"(Profile > API tokens; a read-only token is enough for reading) and to set it as the " + EnvAPIToken +
	" environment variable in this MCP server's configuration (or to run `mizban login`), then restart the server")

// apiClient calls the MizbanCloud API. It is safe for concurrent use.
type apiClient struct {
	baseURL   string
	token     string
	userAgent string
	http      *http.Client
	logger    *slog.Logger
}

func newAPIClient(creds Credentials, version string, timeout time.Duration, hc *http.Client, logger *slog.Logger) *apiClient {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if hc == nil {
		hc = &http.Client{}
	}
	c := *hc
	c.Timeout = timeout
	// Never follow redirects: the bearer token must only reach the configured API root.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if version == "" {
		version = "dev"
	}
	return &apiClient{
		baseURL:   strings.TrimRight(creds.BaseURL, "/"),
		token:     creds.Token,
		userAgent: "mizban-mcp/" + version,
		http:      &c,
		logger:    logger,
	}
}

// apiResult is a successful answer: Data for JSON (the envelope's `data`),
// Text for other content types (e.g. the DNS zone file export).
type apiResult struct {
	Data    json.RawMessage
	Text    string
	Message string // the envelope's message, e.g. "Dns record added."
}

// APIError is a failed call. Message comes from the API when it sent one.
type APIError struct {
	Status  int // HTTP status, 0 when no response was received
	Message string
	Details json.RawMessage // validation errors or error data, when present
	Write   bool            // the call was meant to change something
}

func (e *APIError) Error() string {
	var b strings.Builder
	if e.Status > 0 {
		fmt.Fprintf(&b, "MizbanCloud API error (HTTP %d)", e.Status)
	} else {
		b.WriteString("MizbanCloud API request failed")
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	if len(e.Details) > 0 {
		details := e.Details
		// Re-encode: redacts credential fields and undoes PHP's \/ escaping,
		// so that the token scrubber sees the token as it is.
		if d, err := redactJSON(e.Details, false); err == nil {
			details = d
		}
		b.WriteString("; details: ")
		b.WriteString(truncate(string(details), 2000))
	}
	if hint := e.hint(); hint != "" {
		b.WriteString(". ")
		b.WriteString(hint)
	}
	return b.String()
}

func (e *APIError) hint() string {
	switch {
	case e.Status == http.StatusUnauthorized:
		return "The API token is missing, invalid, expired or revoked: ask the user to check " + EnvAPIToken + " (do not ask them to paste the token into the chat)"
	case e.Status == http.StatusForbidden && e.Write:
		return "The change was refused: the API token is probably read-only or has no write grant for this product or resource. Tell the user; do not retry with other tools"
	case e.Status == http.StatusForbidden:
		return "The API token has no access to this product or resource"
	case e.Status == http.StatusPaymentRequired:
		return "The account or service is suspended for an unpaid balance"
	case e.Status == http.StatusTooManyRequests:
		return "Rate limited: wait before retrying"
	case e.Status >= 500:
		return "MizbanCloud service error: retry later"
	case e.Status >= 300 && e.Status < 400:
		return "Unexpected redirect; check " + EnvAPIURL
	}
	return ""
}

// envelope is the standard MizbanCloud answer {success, message, data}.
type envelope struct {
	Success *bool           `json:"success"`
	Message json.RawMessage `json:"message"`
	Data    json.RawMessage `json:"data"`
	Errors  json.RawMessage `json:"errors"`
}

// do performs one API call. path is relative to the API root and starts
// with /v1/. body, when non-nil, is sent as JSON.
func (c *apiClient) do(ctx context.Context, method, path string, query url.Values, body any) (*apiResult, error) {
	write := method != http.MethodGet
	if c.token == "" {
		return nil, errNoToken
	}
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encoding request body: %w", err)
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "en")
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		c.logger.Warn("api call failed", "method", method, "path", path, "error", errors.Unwrap(err))
		return nil, &APIError{Message: requestErrorText(err), Write: write}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	c.logger.Info("api call", "method", method, "path", path, "status", resp.StatusCode, "duration", time.Since(start).Round(time.Millisecond))
	if err != nil {
		return nil, &APIError{Status: resp.StatusCode, Message: "reading the response failed: " + err.Error(), Write: write}
	}
	if len(raw) > maxResponseBytes {
		return nil, &APIError{Status: resp.StatusCode, Message: fmt.Sprintf("the response is larger than %d MiB", maxResponseBytes>>20), Write: write}
	}
	return parseResponse(resp.StatusCode, resp.Header.Get("Content-Type"), raw, write)
}

func parseResponse(status int, contentType string, raw []byte, write bool) (*apiResult, error) {
	mt, _, _ := mime.ParseMediaType(contentType)
	trimmed := bytes.TrimSpace(raw)
	looksJSON := strings.Contains(mt, "json") || (mt == "" && len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '['))
	failed := status < 200 || status > 299

	if len(trimmed) == 0 && !failed { // e.g. 204 No Content
		return &apiResult{Data: json.RawMessage("null")}, nil
	}
	if !looksJSON || !json.Valid(trimmed) {
		if failed {
			return nil, &APIError{Status: status, Message: errorSnippet(trimmed), Write: write}
		}
		if looksJSON {
			return nil, &APIError{Status: status, Message: "the API answered with invalid JSON", Write: write}
		}
		return &apiResult{Text: string(raw)}, nil
	}

	var env envelope
	if trimmed[0] != '{' || json.Unmarshal(trimmed, &env) != nil || env.Success == nil {
		// Not the standard envelope.
		if failed {
			return nil, &APIError{Status: status, Message: errorSnippet(trimmed), Write: write}
		}
		return &apiResult{Data: json.RawMessage(trimmed)}, nil
	}
	if failed || !*env.Success {
		e := &APIError{Status: status, Message: messageText(env.Message), Write: write}
		if !isEmptyJSON(env.Errors) {
			e.Details = env.Errors
		} else if !isEmptyJSON(env.Data) {
			e.Details = env.Data
		}
		if e.Message == "" && !failed {
			e.Message = "the API reported success: false"
		}
		return nil, e
	}
	data := env.Data
	if len(data) == 0 {
		data = json.RawMessage("null")
	}
	return &apiResult{Data: data, Message: messageText(env.Message)}, nil
}

// messageText turns the envelope message (normally a string, sometimes an
// object of validation messages) into text.
func messageText(m json.RawMessage) string {
	if len(m) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(m, &s) == nil {
		return s
	}
	return string(m)
}

func isEmptyJSON(r json.RawMessage) bool {
	switch strings.TrimSpace(string(r)) {
	case "", "null", "[]", "{}", `""`:
		return true
	}
	return false
}

func errorSnippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "<!doctype") || strings.HasPrefix(strings.ToLower(s), "<html") {
		return "the API answered with an HTML error page"
	}
	return truncate(s, 300)
}

func requestErrorText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return "the request timed out"
		}
		err = ue.Err // drop the URL, keep the cause
	}
	if errors.Is(err, context.Canceled) {
		return "the request was cancelled"
	}
	return err.Error()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Do not cut a UTF-8 sequence in half.
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n] + "..."
}
