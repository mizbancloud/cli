package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every endpoint a tool calls must be a documented operation of the OpenAPI
// specs, with the same method.
func TestToolEndpointsAreDocumented(t *testing.T) {
	for _, tool := range AllTools() {
		if tool.Name == "api_get" || tool.Name == "list_api_paths" {
			continue
		}
		if len(tool.Endpoints) == 0 {
			t.Errorf("%s: no endpoint recorded", tool.Name)
		}
		for _, e := range tool.Endpoints {
			method, path, _ := strings.Cut(e, " ")
			ep, ok := findEndpoint(method, path)
			if !ok {
				t.Errorf("%s: %s is not in the OpenAPI catalog", tool.Name, e)
				continue
			}
			if tool.ReadOnly && method != "GET" && ep.Path != cdnPrefix+"/domains/{domain_id}/reports" {
				t.Errorf("%s: read-only tool calls %s", tool.Name, e)
			}
		}
	}
	for path := range apiGetDenied {
		if _, ok := findEndpoint("GET", path); !ok {
			t.Errorf("denied path %s is not a documented GET", path)
		}
	}
}

func TestResolveCredentials(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

	c, err := ResolveCredentials(env(nil), "", "")
	if err != nil || c.Token != "" || c.BaseURL != DefaultAPIURL || c.TokenSource != "" {
		t.Errorf("defaults: %+v %v", c, err)
	}
	c, _ = ResolveCredentials(env(nil), "cfg-token", "https://auth.mizbancloud.com/api")
	if c.Token != "cfg-token" || c.TokenSource != "CLI config file" {
		t.Errorf("config: %+v", c)
	}
	c, _ = ResolveCredentials(env(map[string]string{legacyEnvAPIToken: "legacy"}), "cfg-token", "")
	if c.Token != "legacy" {
		t.Errorf("legacy env must win over config: %+v", c)
	}
	c, _ = ResolveCredentials(env(map[string]string{EnvAPIToken: " Bearer env-token ", legacyEnvAPIToken: "legacy", EnvAPIURL: "https://api.example.test/api/v1/"}), "cfg-token", "https://other.example/api")
	if c.Token != "env-token" || c.BaseURL != "https://api.example.test/api" || strings.Contains(c.TokenSource, "env-token") {
		t.Errorf("env: %+v", c)
	}

	for raw, want := range map[string]string{
		"https://auth.mizbancloud.com":         "https://auth.mizbancloud.com/api",
		"https://auth.mizbancloud.com/":        "https://auth.mizbancloud.com/api",
		"https://auth.mizbancloud.com/api/":    "https://auth.mizbancloud.com/api",
		"https://auth.mizbancloud.com/api/v1":  "https://auth.mizbancloud.com/api",
		"http://127.0.0.1:8080":                "http://127.0.0.1:8080/api",
		"http://localhost:9/api":               "http://localhost:9/api",
		"https://gw.example.com/mizban/api/v1": "https://gw.example.com/mizban/api",
	} {
		if got, err := NormalizeBaseURL(raw); err != nil || got != want {
			t.Errorf("NormalizeBaseURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"http://auth.mizbancloud.com/api", "ftp://x/api", "auth.mizbancloud.com", "https://user:pw@x.com/api", "https://x.com/api?a=1", ""} {
		if got, err := NormalizeBaseURL(raw); err == nil {
			t.Errorf("NormalizeBaseURL(%q) = %q, want an error", raw, got)
		}
	}
}

func TestResolveAPIGet(t *testing.T) {
	ep, p, q, err := resolveAPIGet("/api/v1/cloud/ssh/969", nil)
	if err != nil || ep.Path != "/v1/cloud/ssh/{ssh_id}" || p != "/v1/cloud/ssh/969" || len(q) != 0 {
		t.Errorf("ssh_id: %+v %q %v %v", ep, p, q, err)
	}
	// The literal /v1/cloud/servers/traffics must not be read as {server_id}.
	if ep, _, _, err := resolveAPIGet("/v1/cloud/servers/traffics", nil); err != nil || ep.Path != "/v1/cloud/servers/traffics" {
		t.Errorf("traffics: %+v %v", ep, err)
	}
	if ep, _, _, err := resolveAPIGet("/v1/live/service/vod/uploads/0f8fad5bd9cb469fa16570867728950e", nil); err != nil || ep.Path != "/v1/live/service/vod/uploads/{uuid}" {
		t.Errorf("uuid: %+v %v", ep, err)
	}
	_, _, q, err = resolveAPIGet("/v1/live/service/vod/uploads", map[string]any{"active": true, "channel_id": 12.0})
	if err != nil || q.Get("active") != "1" || q.Get("channel_id") != "12" {
		t.Errorf("query values: %v %v", q, err)
	}
	for _, bad := range []string{"/v1/live/service/vod/uploads/..", "/v1/live/service/vod/uploads/.hidden", "/v1/cloud/servers/1/../2", "/v1//cloud/servers", "/v1/cloud/servers/1.5"} {
		if _, _, _, err := resolveAPIGet(bad, nil); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, _, _, err := resolveAPIGet("/v1/cloud/servers", map[string]any{"a": []any{1}}); err == nil {
		t.Error("array query value accepted")
	}
}

func TestRedaction(t *testing.T) {
	in := `{"password":"p","default_password":"d","s3_secret_key":"s","recaptcha_v3_secret":"r","key":"k","token":"t",
		"secrets_redacted":true,"access_key":"AK","watch_token":"w","nested":[{"passcode":1234,"privatekey":"-----BEGIN"}],"empty_password":""}`
	out, err := redactJSON([]byte(in), false)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, leak := range []string{`"p"`, `"d"`, `"s"`, `"r"`, `"t"`, "1234", "BEGIN"} {
		if strings.Contains(s, leak) {
			t.Errorf("%s leaked in %s", leak, s)
		}
	}
	for _, keep := range []string{`"key":"k"`, `"secrets_redacted":true`, `"access_key":"AK"`, `"watch_token":"w"`, `"empty_password":""`} {
		if !strings.Contains(s, keep) {
			t.Errorf("%s missing from %s", keep, s)
		}
	}
	live, _ := redactJSON([]byte(`{"key":"k"}`), true)
	if string(live) != `{"key":"[redacted]"}` {
		t.Errorf("live key: %s", live)
	}
	if got := (scrubber{token: testToken}).scrub("a " + testToken + " b"); got != "a [redacted] b" {
		t.Errorf("scrub = %q", got)
	}
	slashed := scrubber{token: "$2y$10$abc/def.ghi/jkl"}
	if got := slashed.scrub(`"$2y$10$abc\/def.ghi\/jkl" and $2y$10$abc/def.ghi/jkl`); got != `"[redacted]" and [redacted]` {
		t.Errorf("scrub of a PHP-escaped token = %q", got)
	}
	e := &APIError{Status: 422, Message: "invalid", Details: []byte(`{"token":["x"],"note":"س a\/b"}`)}
	if got := e.Error(); !strings.Contains(got, `"note":"س a/b"`) || strings.Contains(got, `["x"]`) {
		t.Errorf("APIError details not re-encoded: %s", got)
	}
	if got := capOutput(strings.Repeat("x", maxOutputChars+10)); !strings.Contains(got, "output truncated") || len(got) > maxOutputChars+200 {
		t.Errorf("capOutput did not truncate (len %d)", len(got))
	}
}

// docs/mcp.md must carry the same client snippets as `mizban mcp --help`.
func TestDocsMatchHelp(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "mcp.md"))
	if err != nil {
		t.Fatal(err)
	}
	docs := strings.ReplaceAll(string(raw), "\r\n", "\n")
	help := HelpText()
	for name, snippet := range map[string]string{
		"Claude Code": SnippetClaudeCode, "Codex": SnippetCodex, "Cursor": SnippetCursor,
		"VS Code": SnippetVSCode, "Windsurf": SnippetWindsurf,
	} {
		if !strings.Contains(docs, snippet) {
			t.Errorf("docs/mcp.md lacks the %s snippet:\n%s", name, snippet)
		}
		if !strings.Contains(help, strings.ReplaceAll(snippet, "\n", "\n  ")) {
			t.Errorf("help lacks the %s snippet", name)
		}
	}
	for _, tool := range AllTools() {
		if !strings.Contains(docs, "`"+tool.Name+"`") {
			t.Errorf("docs/mcp.md does not document the tool %s", tool.Name)
		}
		if !strings.Contains(help, tool.Name) {
			t.Errorf("help does not list the tool %s", tool.Name)
		}
	}
	for _, want := range []string{"~/.codex/config.toml", ".cursor/mcp.json", ".vscode/mcp.json", `"servers"`, "~/.codeium/windsurf/mcp_config.json", "--read-only", "--tools"} {
		if !strings.Contains(docs, want) || !strings.Contains(help, want) {
			t.Errorf("docs or help lacks %q", want)
		}
	}
}
