package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const testToken = "test-token-0123456789"

func newTestServer(t *testing.T, status int, body string, check func(*http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if check != nil {
			check(r)
		}
		w.Header().Set("Content-Type", "application/json")
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "30")
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSuccessEnvelope(t *testing.T) {
	srv := newTestServer(t, 200, `{"success":true,"message":"ok","data":[{"id":1}]}`, func(r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		if r.URL.Path != "/api/v1/cloud/servers" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "mizban-cli/") {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
	})

	resp, err := New(srv.URL+"/api/", testToken).Get("/v1/cloud/servers")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(resp.Data) != `[{"id":1}]` || resp.Message != "ok" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	items, err := ParseData[[]struct{ ID int }](resp)
	if err != nil || len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("ParseData: %v %+v", err, items)
	}
}

func TestBodyWithoutEnvelopeIsData(t *testing.T) {
	srv := newTestServer(t, 200, `[{"id":7}]`, nil)
	resp, err := New(srv.URL, testToken).Get("/x")
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.Data) != `[{"id":7}]` {
		t.Fatalf("Data = %s", resp.Data)
	}
}

func TestValidationErrorShowsFieldsAndStatus(t *testing.T) {
	body := `{"success":false,"message":"The given data was invalid.","errors":{"name":["The name field is required."],"size":"must be at least 10"}}`
	srv := newTestServer(t, 422, body, nil)

	_, err := New(srv.URL, testToken).Post("/v1/cloud/volumes", map[string]int{"size": 1})
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *Error, got %T %v", err, err)
	}
	if apiErr.StatusCode != 422 {
		t.Fatalf("StatusCode = %d", apiErr.StatusCode)
	}
	if got := apiErr.Fields["name"]; len(got) != 1 || got[0] != "The name field is required." {
		t.Fatalf("Fields[name] = %v", got)
	}
	if got := apiErr.Fields["size"]; len(got) != 1 || got[0] != "must be at least 10" {
		t.Fatalf("Fields[size] = %v", got)
	}
	msg := err.Error()
	for _, want := range []string{"HTTP 422", "The given data was invalid.", "name: The name field is required.", "size: must be at least 10"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
}

func TestErrorsAsListOrString(t *testing.T) {
	srv := newTestServer(t, 400, `{"success":false,"message":"bad","errors":["first","second"]}`, nil)
	_, err := New(srv.URL, testToken).Get("/x")
	var apiErr *Error
	if !errors.As(err, &apiErr) || len(apiErr.Fields[""]) != 2 {
		t.Fatalf("list errors not parsed: %#v", err)
	}

	srv = newTestServer(t, 400, `{"error":"plain failure"}`, nil)
	_, err = New(srv.URL, testToken).Get("/x")
	if !errors.As(err, &apiErr) || apiErr.Message != "plain failure" {
		t.Fatalf("error field not used as message: %#v", err)
	}
}

func TestSuccessFalseWithHTTP200IsError(t *testing.T) {
	srv := newTestServer(t, 200, `{"success":false,"message":"Domain is not active"}`, nil)
	_, err := New(srv.URL, testToken).Get("/x")
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *Error, got %v", err)
	}
	if apiErr.StatusCode != 200 || !strings.Contains(err.Error(), "Domain is not active") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUnauthorizedMentionsHowToAuthenticate(t *testing.T) {
	srv := newTestServer(t, 401, `{"message":"Unauthenticated."}`, nil)
	_, err := New(srv.URL, testToken).Get("/x")
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{"HTTP 401", "Unauthenticated.", "MIZBANCLOUD_API_TOKEN", "mizban login"} {
		if !strings.Contains(msg, want) {
			t.Errorf("401 error %q does not contain %q", msg, want)
		}
	}
}

func TestForbiddenMentionsReadOnlyTokens(t *testing.T) {
	srv := newTestServer(t, 403, `{"success":false,"message":"This token is read-only"}`, nil)
	_, err := New(srv.URL, testToken).Delete("/v1/cloud/servers/1")
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") || !strings.Contains(err.Error(), "Read-only") {
		t.Fatalf("unexpected 403 error: %v", err)
	}
}

func TestRateLimitedIncludesRetryAfter(t *testing.T) {
	srv := newTestServer(t, 429, `{"message":"Too Many Attempts."}`, nil)
	_, err := New(srv.URL, testToken).Get("/x")
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.RetryAfter != "30" || !strings.Contains(err.Error(), "30") {
		t.Fatalf("unexpected 429 error: %v", err)
	}
}

func TestHTMLErrorPageIsNotDumped(t *testing.T) {
	srv := newTestServer(t, 502, "<html><body><h1>502 Bad Gateway</h1></body></html>", nil)
	_, err := New(srv.URL, testToken).Get("/x")
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "<html>") || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestNonJSONSuccessIsError(t *testing.T) {
	srv := newTestServer(t, 200, "OK but not json", nil)
	if _, err := New(srv.URL, testToken).Get("/x"); err == nil {
		t.Fatal("expected error for non-JSON body")
	}
}

func TestNoTokenFailsWithoutRequest(t *testing.T) {
	called := false
	srv := newTestServer(t, 200, `{"success":true}`, func(*http.Request) { called = true })
	_, err := New(srv.URL, "").Get("/x")
	if !errors.Is(err, ErrNoToken) {
		t.Fatalf("expected ErrNoToken, got %v", err)
	}
	if called {
		t.Fatal("request was sent without a token")
	}
	if !strings.Contains(err.Error(), "MIZBANCLOUD_API_TOKEN") {
		t.Fatalf("ErrNoToken should mention MIZBANCLOUD_API_TOKEN: %v", err)
	}
}

func TestTokenIsRedactedFromErrors(t *testing.T) {
	body := `{"success":false,"message":"invalid token ` + testToken + `","errors":{"token":["` + testToken + ` is revoked"]}}`
	srv := newTestServer(t, 401, body, nil)
	_, err := New(srv.URL, testToken).Get("/x")
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("token leaked in error: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected redaction marker: %v", err)
	}
}

func TestNetworkErrorDoesNotLeakToken(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens any more

	_, err := New(url, testToken).Get("/x")
	if err == nil {
		t.Fatal("expected network error")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("token leaked: %v", err)
	}
}

func TestNewClientUsesEnvironmentOverConfigFile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := dir + "/config.yaml"
	t.Setenv("MIZBANCLOUD_CONFIG", cfgPath)
	if err := writeFile(cfgPath, "token: file-token\nbase_url: http://127.0.0.1:1/unused\n"); err != nil {
		t.Fatal(err)
	}

	var gotAuth string
	srv := newTestServer(t, 200, `{"success":true,"data":{}}`, func(r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
	})
	t.Setenv("MIZBANCLOUD_API_URL", srv.URL)
	t.Setenv("MIZBANCLOUD_API_TOKEN", "env-token")

	if _, err := NewClient().Get("/v1/auth/profile"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if gotAuth != "Bearer env-token" {
		t.Fatalf("Authorization = %q, want the env token", gotAuth)
	}
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
