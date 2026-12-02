// Package api is a small client for the MizbanCloud REST API.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/mizbancloud/cli/pkg/config"
)

// maxResponseSize caps how much of a response body is read.
const maxResponseSize = 32 << 20

// ErrNoToken is returned when no API token is configured.
var ErrNoToken = errors.New("not authenticated: no API token found; set " + config.EnvToken + " or run 'mizban login'")

// Client calls the MizbanCloud API with a bearer token.
type Client struct {
	httpClient *http.Client
	baseURL    string
	token      string
	userAgent  string
}

// Response is the standard API envelope of a successful call.
type Response struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// NewClient returns a client using the effective configuration
// (environment variables first, then the config file).
func NewClient() *Client {
	cfg := config.GetConfig()
	token, _ := cfg.EffectiveToken()
	baseURL, _ := cfg.EffectiveBaseURL()
	return New(baseURL, token)
}

// New returns a client for baseURL authenticating with token.
func New(baseURL, token string) *Client {
	version, _, _ := config.BuildInfo()
	return &Client{
		httpClient: &http.Client{Timeout: 30 * time.Second},
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      strings.TrimSpace(token),
		userAgent:  fmt.Sprintf("mizban-cli/%s (%s/%s)", version, runtime.GOOS, runtime.GOARCH),
	}
}

func (c *Client) request(method, endpoint string, body interface{}) (*Response, error) {
	if c.token == "" {
		return nil, ErrNoToken
	}

	var reqBody io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("error encoding request body: %w", err)
		}
		reqBody = bytes.NewReader(jsonBody)
	}

	req, err := http.NewRequest(method, c.baseURL+endpoint, reqBody)
	if err != nil {
		return nil, fmt.Errorf("error creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// *url.Error carries method and URL, never headers.
		return nil, fmt.Errorf("request failed: %s", c.redact(err.Error()))
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("error reading response (HTTP %d): %w", resp.StatusCode, err)
	}

	return c.parse(resp, respBody)
}

// envelope is the loosely typed shape of an API response.
type envelope struct {
	Success *bool           `json:"success"`
	Message json.RawMessage `json:"message"`
	Error   json.RawMessage `json:"error"`
	Errors  json.RawMessage `json:"errors"`
	Data    json.RawMessage `json:"data"`
}

func (c *Client) parse(resp *http.Response, body []byte) (*Response, error) {
	trimmed := bytes.TrimSpace(body)
	var env envelope
	isObject := len(trimmed) > 0 && trimmed[0] == '{' && json.Unmarshal(trimmed, &env) == nil
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300

	if !ok {
		return nil, c.newError(resp, env, isObject, trimmed)
	}

	switch {
	case len(trimmed) == 0:
		return &Response{Success: true}, nil
	case isObject:
		if env.Success != nil && !*env.Success {
			return nil, c.newError(resp, env, true, trimmed)
		}
		data := env.Data
		if env.Success == nil && len(env.Data) == 0 {
			// Not the usual envelope: the whole body is the payload.
			data = json.RawMessage(trimmed)
		}
		return &Response{Success: true, Message: rawText(env.Message), Data: data}, nil
	case json.Valid(trimmed):
		return &Response{Success: true, Data: json.RawMessage(trimmed)}, nil
	default:
		return nil, &Error{
			StatusCode: resp.StatusCode,
			Message:    "unexpected response from API (not JSON)",
		}
	}
}

func (c *Client) newError(resp *http.Response, env envelope, isObject bool, body []byte) *Error {
	e := &Error{StatusCode: resp.StatusCode}
	if isObject {
		e.Message = rawText(env.Message)
		if e.Message == "" {
			e.Message = rawText(env.Error)
		}
		e.Fields = parseFieldErrors(env.Errors)
	} else if len(body) > 0 && body[0] != '<' { // skip HTML error pages
		e.Message = firstLine(string(body), 200)
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		e.RetryAfter = resp.Header.Get("Retry-After")
	}

	e.Message = c.redact(e.Message)
	for k, msgs := range e.Fields {
		for i := range msgs {
			msgs[i] = c.redact(msgs[i])
		}
		e.Fields[k] = msgs
	}
	return e
}

// redact removes the API token from s, in case a server or proxy echoes it.
func (c *Client) redact(s string) string {
	if len(c.token) < 4 {
		return s
	}
	return strings.ReplaceAll(s, c.token, "[REDACTED]")
}

func (c *Client) Get(endpoint string) (*Response, error) {
	return c.request(http.MethodGet, endpoint, nil)
}

func (c *Client) Post(endpoint string, body interface{}) (*Response, error) {
	return c.request(http.MethodPost, endpoint, body)
}

func (c *Client) Put(endpoint string, body interface{}) (*Response, error) {
	return c.request(http.MethodPut, endpoint, body)
}

func (c *Client) Delete(endpoint string) (*Response, error) {
	return c.request(http.MethodDelete, endpoint, nil)
}

// ParseData decodes the data field of resp into T.
func ParseData[T any](resp *Response) (T, error) {
	var result T
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return result, fmt.Errorf("error parsing data: %w", err)
	}
	return result, nil
}
