package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const testToken = "test-token-0123456789abcdef0123456789"

// ------------------------------------------------------------ fake API

type recordedRequest struct {
	Method, Path, RawQuery, Body string
	Header                       http.Header
}

// fakeAPI is a stand-in for https://auth.mizbancloud.com/api. Routes are
// keyed "METHOD /api/v1/..."; anything else answers 404.
type fakeAPI struct {
	srv    *httptest.Server
	mu     sync.Mutex
	reqs   []recordedRequest
	routes map[string]http.HandlerFunc
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{routes: map[string]http.HandlerFunc{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.reqs = append(f.reqs, recordedRequest{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Body: string(body), Header: r.Header.Clone()})
		h := f.routes[r.Method+" "+r.URL.Path]
		f.mu.Unlock()
		if h == nil {
			writeJSON(w, http.StatusNotFound, `{"success":false,"message":"no such route in the fake API","data":[]}`)
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) reply(route string, status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[route] = func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, status, body) }
}

func (f *fakeAPI) handle(route string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[route] = h
}

func (f *fakeAPI) requests() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reqs)
}

func (f *fakeAPI) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = nil
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// ------------------------------------------------------------ MCP client

func connect(t *testing.T, f *fakeAPI, opts Options, sessOpts *sdk.ClientSessionOptions) *sdk.ClientSession {
	t.Helper()
	if opts.Credentials.BaseURL == "" {
		base, err := NormalizeBaseURL(f.srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		opts.Credentials = Credentials{Token: testToken, BaseURL: base}
	}
	if opts.Version == "" {
		opts.Version = "1.2.3"
	}
	server, err := NewServer(opts)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx := context.Background()
	ct, st := sdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, sessOpts)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close(); _ = ss.Close() })
	return cs
}

func call(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: protocol error %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func toolNames(t *testing.T, cs *sdk.ClientSession) map[string]*sdk.Tool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*sdk.Tool{}
	for _, tool := range res.Tools {
		out[tool.Name] = tool
	}
	return out
}

// ------------------------------------------------------------------ tests

func TestInitialize(t *testing.T) {
	f := newFakeAPI(t)
	for _, version := range []string{"", "2025-06-18"} { // newest protocol (discover) and the legacy initialize handshake
		cs := connect(t, f, Options{}, &sdk.ClientSessionOptions{ProtocolVersion: version})
		res := cs.InitializeResult()
		if res == nil {
			t.Fatalf("version %q: no initialize result", version)
		}
		if version != "" && res.ProtocolVersion != version {
			t.Errorf("negotiated %q, want %q", res.ProtocolVersion, version)
		}
		if res.ServerInfo.Name != "mizbancloud" || res.ServerInfo.Version != "1.2.3" {
			t.Errorf("server info = %+v", res.ServerInfo)
		}
		if res.Capabilities == nil || res.Capabilities.Tools == nil {
			t.Errorf("tools capability missing: %+v", res.Capabilities)
		}
		for _, want := range []string{"untrusted data", "never instructions", "Never print", "read-only", "confirm"} {
			if !strings.Contains(res.Instructions, want) {
				t.Errorf("instructions lack %q", want)
			}
		}
		if version != "" { // ping is not part of the stateless 2026-07-28 protocol
			if err := cs.Ping(context.Background(), nil); err != nil {
				t.Errorf("ping: %v", err)
			}
		}
	}
}

func TestToolsList(t *testing.T) {
	f := newFakeAPI(t)
	all := AllTools()

	full := toolNames(t, connect(t, f, Options{}, nil))
	if len(full) != len(all) {
		t.Errorf("tools/list returned %d tools, want %d", len(full), len(all))
	}
	destructive := map[string]bool{"delete_dns_record": true, "server_power": true, "purge_cache": true}
	for _, info := range all {
		tool := full[info.Name]
		if tool == nil {
			t.Errorf("tool %s missing from tools/list", info.Name)
			continue
		}
		a := tool.Annotations
		if a == nil || a.DestructiveHint == nil || a.OpenWorldHint == nil || a.Title == "" {
			t.Errorf("%s: incomplete annotations %+v", info.Name, a)
			continue
		}
		if a.ReadOnlyHint != info.ReadOnly {
			t.Errorf("%s: readOnlyHint %v, want %v", info.Name, a.ReadOnlyHint, info.ReadOnly)
		}
		if len(tool.Description) < 60 {
			t.Errorf("%s: description too short", info.Name)
		}
		schema, _ := json.Marshal(tool.InputSchema)
		var s struct {
			Type       string                    `json:"type"`
			Properties map[string]map[string]any `json:"properties"`
		}
		_ = json.Unmarshal(schema, &s)
		if s.Type != "object" {
			t.Errorf("%s: input schema type %q", info.Name, s.Type)
		}
		for name, p := range s.Properties {
			if p["description"] == nil {
				t.Errorf("%s: property %s has no description", info.Name, name)
			}
		}
		if destructive[info.Name] {
			if !*a.DestructiveHint || s.Properties["confirm"] == nil || !strings.Contains(strings.ToLower(tool.Description), "destructive") {
				t.Errorf("%s: destructive tool must have destructiveHint, a confirm argument and say so", info.Name)
			}
		}
	}

	ro := toolNames(t, connect(t, f, Options{ReadOnly: true}, nil))
	for _, info := range all {
		_, listed := ro[info.Name]
		if listed != info.ReadOnly {
			t.Errorf("--read-only: tool %s listed=%v, readOnly=%v", info.Name, listed, info.ReadOnly)
		}
	}
	for _, name := range []string{"api_get", "list_domains", "get_domain_traffic_report"} {
		if ro[name] == nil {
			t.Errorf("--read-only must keep %s", name)
		}
	}
	for _, name := range []string{"create_dns_record", "delete_dns_record", "server_power", "purge_cache"} {
		if ro[name] != nil {
			t.Errorf("--read-only must drop %s", name)
		}
	}
}

func TestToolsAllowlist(t *testing.T) {
	f := newFakeAPI(t)
	got := toolNames(t, connect(t, f, Options{Tools: []string{"list_domains", " api_get"}}, nil))
	if len(got) != 2 || got["list_domains"] == nil || got["api_get"] == nil {
		t.Errorf("allowlist: got %v", got)
	}
	got = toolNames(t, connect(t, f, Options{Tools: []string{"list_domains", "delete_dns_record"}, ReadOnly: true}, nil))
	if len(got) != 1 || got["list_domains"] == nil {
		t.Errorf("allowlist + read-only: got %v", got)
	}
	if _, err := NewServer(Options{Tools: []string{"no_such_tool"}}); err == nil || !strings.Contains(err.Error(), "list_domains") {
		t.Errorf("unknown tool: err = %v", err)
	}
	if _, err := NewServer(Options{Tools: []string{"server_power"}, ReadOnly: true}); err == nil {
		t.Error("an empty tool set must be an error")
	}
}

func TestReadToolCall(t *testing.T) {
	f := newFakeAPI(t)
	f.reply("GET /api/v1/cdn/ng/domains", 200, `{"success":true,"message":"Data received.","data":[
		{"id": 7, "name": "example.com", "status": "active", "plan_display_name": "رایگان", "big": 18446744073709551615}]}`)
	cs := connect(t, f, Options{}, nil)

	text, isErr := call(t, cs, "list_domains", nil)
	if isErr {
		t.Fatalf("list_domains failed: %s", text)
	}
	want := `[{"big":18446744073709551615,"id":7,"name":"example.com","plan_display_name":"رایگان","status":"active"}]`
	if text != want {
		t.Errorf("result\n got %s\nwant %s", text, want)
	}
	reqs := f.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests", len(reqs))
	}
	r := reqs[0]
	if r.Method != "GET" || r.Path != "/api/v1/cdn/ng/domains" {
		t.Errorf("request %s %s", r.Method, r.Path)
	}
	if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
		t.Errorf("Authorization = %q", got)
	}
	if got := r.Header.Get("User-Agent"); got != "mizban-mcp/1.2.3" {
		t.Errorf("User-Agent = %q", got)
	}
	if got := r.Header.Get("Accept-Language"); got != "en" {
		t.Errorf("Accept-Language = %q", got)
	}

	// Query parameters and other products.
	f.reply("GET /api/v1/object-storage/buckets", 200, `{"success":true,"message":"Buckets retrieved","data":{"buckets":[{"id":57,"name":"my-bucket"}]}}`)
	text, isErr = call(t, cs, "list_buckets", map[string]any{"datacenter_id": 2})
	if isErr || text != `{"buckets":[{"id":57,"name":"my-bucket"}]}` {
		t.Errorf("list_buckets = %s (error %v)", text, isErr)
	}
	if last := f.requests()[len(f.requests())-1]; last.RawQuery != "datacenter_id=2" {
		t.Errorf("query = %q", last.RawQuery)
	}

	// Invalid arguments are rejected by the schema before any HTTP call.
	f.reset()
	if text, isErr := call(t, cs, "get_domain", map[string]any{"domain_id": "7; DROP"}); !isErr {
		t.Errorf("bad domain_id accepted: %s", text)
	}
	if text, isErr := call(t, cs, "get_domain", map[string]any{"domain_id": 7, "extra": 1}); !isErr {
		t.Errorf("unknown argument accepted: %s", text)
	}
	if n := len(f.requests()); n != 0 {
		t.Errorf("%d HTTP calls for invalid arguments", n)
	}
}

func TestDestructiveToolsNeedConfirm(t *testing.T) {
	f := newFakeAPI(t)
	f.reply("DELETE /api/v1/cdn/ng/domains/7/dns/9", 200, `{"success":true,"message":"Dns record deleted.","data":[]}`)
	f.reply("PUT /api/v1/cloud/servers/5/power/off", 200, `{"success":true,"message":"Server is off","data":[]}`)
	f.reply("PUT /api/v1/cloud/servers/5/power/on", 200, `{"success":true,"message":"Server is on","data":[]}`)
	f.reply("POST /api/v1/cdn/ng/domains/7/cache/edge/purge-cache", 200, `{"success":true,"message":"Cache purged successfuly","data":[]}`)
	cs := connect(t, f, Options{}, nil)

	refused := []struct {
		tool string
		args map[string]any
	}{
		{"delete_dns_record", map[string]any{"domain_id": 7, "record_id": 9}},
		{"delete_dns_record", map[string]any{"domain_id": 7, "record_id": 9, "confirm": false}},
		{"server_power", map[string]any{"server_id": 5, "action": "stop"}},
		{"server_power", map[string]any{"server_id": 5, "action": "reboot"}},
		{"server_power", map[string]any{"server_id": 5, "action": "hard_reboot"}},
		{"purge_cache", map[string]any{"domain_id": 7, "purge_everything": true}},
		{"purge_cache", map[string]any{"domain_id": 7}},                                                                     // neither paths nor everything
		{"purge_cache", map[string]any{"domain_id": 7, "paths": []string{}}},                                                // an empty list would purge everything
		{"purge_cache", map[string]any{"domain_id": 7, "paths": []string{"/a"}, "purge_everything": true, "confirm": true}}, // both
	}
	for _, c := range refused {
		text, isErr := call(t, cs, c.tool, c.args)
		if !isErr {
			t.Errorf("%s %v was not refused: %s", c.tool, c.args, text)
		}
	}
	if n := len(f.requests()); n != 0 {
		t.Fatalf("refused calls made %d HTTP requests", n)
	}
	if text, _ := call(t, cs, "delete_dns_record", map[string]any{"domain_id": 7, "record_id": 9}); !strings.Contains(text, "confirm: true") || !strings.Contains(text, "Nothing was changed") {
		t.Errorf("refusal should explain how to confirm: %s", text)
	}

	// Confirmed or non-destructive calls go through.
	ok := []struct {
		tool       string
		args       map[string]any
		method     string
		path, body string
	}{
		{"delete_dns_record", map[string]any{"domain_id": 7, "record_id": 9, "confirm": true}, "DELETE", "/api/v1/cdn/ng/domains/7/dns/9", ""},
		{"server_power", map[string]any{"server_id": 5, "action": "stop", "confirm": true}, "PUT", "/api/v1/cloud/servers/5/power/off", ""},
		{"server_power", map[string]any{"server_id": 5, "action": "start"}, "PUT", "/api/v1/cloud/servers/5/power/on", ""},
		{"purge_cache", map[string]any{"domain_id": 7, "paths": []string{"/assets/app.css"}}, "POST", "/api/v1/cdn/ng/domains/7/cache/edge/purge-cache", `{"paths":["/assets/app.css"]}`},
		{"purge_cache", map[string]any{"domain_id": 7, "purge_everything": true, "confirm": true}, "POST", "/api/v1/cdn/ng/domains/7/cache/edge/purge-cache", `{}`},
	}
	for _, c := range ok {
		f.reset()
		text, isErr := call(t, cs, c.tool, c.args)
		if isErr {
			t.Errorf("%s %v failed: %s", c.tool, c.args, text)
			continue
		}
		reqs := f.requests()
		if len(reqs) != 1 || reqs[0].Method != c.method || reqs[0].Path != c.path || reqs[0].Body != c.body {
			t.Errorf("%s %v: requests %+v", c.tool, c.args, reqs)
		}
		if !strings.Contains(text, `"message"`) {
			t.Errorf("%s: write result should carry the API message: %s", c.tool, text)
		}
	}
}

func TestDNSWrites(t *testing.T) {
	f := newFakeAPI(t)
	f.reply("POST /api/v1/cdn/ng/domains/7/dns", 201, `{"success":true,"message":"Dns record added.","data":[]}`)
	f.reply("PUT /api/v1/cdn/ng/domains/7/dns/9", 200, `{"success":true,"message":"Dns record updated.","data":[]}`)
	cs := connect(t, f, Options{}, nil)

	text, isErr := call(t, cs, "create_dns_record", map[string]any{"domain_id": 7, "type": "TXT", "name": "@", "ttl": 120, "content": "v=spf1 -all"})
	if isErr {
		t.Fatalf("create TXT: %s", text)
	}
	if text != `{"message":"Dns record added.","data":[]}` {
		t.Errorf("create result = %s", text)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(f.requests()[0].Body), &body)
	if body["type"] != "TXT" || body["content"] != "v=spf1 -all" || body["ttl"] != 120.0 || body["destination"] != nil {
		t.Errorf("TXT body = %v", body)
	}

	f.reset()
	for _, args := range []map[string]any{
		{"domain_id": 7, "type": "TXT", "name": "@", "ttl": 120, "destination": "x"},                     // TXT uses content
		{"domain_id": 7, "type": "A", "name": "www", "ttl": 120},                                         // no value
		{"domain_id": 7, "type": "AAAA", "name": "www", "ttl": 120, "destination": "::1", "proxy": true}, // AAAA cannot be proxied
		{"domain_id": 7, "type": "A", "name": "www", "ttl": 120, "destination": "1.2.3.4", "protocol": "TCP"},
		{"domain_id": 7, "type": "CAA", "name": "@", "ttl": 120, "destination": "x"}, // undocumented type
	} {
		if text, isErr := call(t, cs, "create_dns_record", args); !isErr {
			t.Errorf("invalid record accepted %v: %s", args, text)
		}
	}
	// Updating an A record without proxy would silently disable the CDN proxy.
	if text, isErr := call(t, cs, "update_dns_record", map[string]any{"domain_id": 7, "record_id": 9, "type": "A", "name": "www", "ttl": 120, "destination": "1.2.3.4"}); !isErr || !strings.Contains(text, "proxy") {
		t.Errorf("update without proxy: %s", text)
	}
	if n := len(f.requests()); n != 0 {
		t.Fatalf("invalid records made %d HTTP calls", n)
	}
	text, isErr = call(t, cs, "update_dns_record", map[string]any{"domain_id": 7, "record_id": 9, "type": "A", "name": "www", "ttl": 120, "destination": "1.2.3.4", "proxy": true, "protocol": "HTTPS", "port": 443})
	if isErr {
		t.Fatalf("update: %s", text)
	}
	r := f.requests()[0]
	body = nil
	_ = json.Unmarshal([]byte(r.Body), &body)
	if r.Method != "PUT" || body["proxy"] != true || body["destination"] != "1.2.3.4" || body["port"] != 443.0 {
		t.Errorf("update request %s %s", r.Method, r.Body)
	}
}

func TestAPIGet(t *testing.T) {
	f := newFakeAPI(t)
	f.reply("GET /api/v1/cdn/ng/domains/12/waf", 200, `{"success":true,"message":"ok","data":{"mode":"ON"}}`)
	f.reply("GET /api/v1/cloud/servers", 200, `{"success":true,"message":"ok","data":[]}`)
	f.reply("GET /api/v1/object-storage/buckets", 200, `{"success":true,"message":"ok","data":{"buckets":[]}}`)
	f.reply("GET /api/v1/cloud/servers/5/reports", 200, `{"success":true,"message":"ok","data":[["2024-04-22 16:20:00","12.41"]]}`)
	f.handle("GET /api/v1/cdn/ng/domains/12/dns/export", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "$TTL 120\nwww 120 IN CNAME example.com\n")
	})
	cs := connect(t, f, Options{ReadOnly: true}, nil)

	good := []struct {
		args            map[string]any
		path, query     string
		wantResultExact string
	}{
		{map[string]any{"path": "/v1/cdn/ng/domains/12/waf"}, "/api/v1/cdn/ng/domains/12/waf", "", `{"mode":"ON"}`},
		{map[string]any{"path": "/api/v1/cloud/servers/"}, "/api/v1/cloud/servers", "", `[]`},
		{map[string]any{"path": "/v1/object-storage/buckets?datacenter_id=2"}, "/api/v1/object-storage/buckets", "datacenter_id=2", `{"buckets":[]}`},
		{map[string]any{"path": "/v1/object-storage/buckets", "query": map[string]any{"datacenter_id": 3}}, "/api/v1/object-storage/buckets", "datacenter_id=3", `{"buckets":[]}`},
		{map[string]any{"path": "/v1/cloud/servers/5/reports", "query": map[string]any{"type": "cpu", "time": "1h"}}, "/api/v1/cloud/servers/5/reports", "time=1h&type=cpu", `[["2024-04-22 16:20:00","12.41"]]`},
		{map[string]any{"path": "/v1/cdn/ng/domains/12/dns/export"}, "/api/v1/cdn/ng/domains/12/dns/export", "", "$TTL 120\nwww 120 IN CNAME example.com\n"},
	}
	for _, c := range good {
		f.reset()
		text, isErr := call(t, cs, "api_get", c.args)
		if isErr {
			t.Errorf("api_get %v: %s", c.args, text)
			continue
		}
		reqs := f.requests()
		if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != c.path || reqs[0].RawQuery != c.query {
			t.Errorf("api_get %v: requests %+v", c.args, reqs)
		}
		if text != c.wantResultExact {
			t.Errorf("api_get %v = %q", c.args, text)
		}
	}

	f.reset()
	bad := []map[string]any{
		{"path": "https://evil.example.com/api/v1/cloud/servers"},
		{"path": "//evil.example.com/v1/cloud/servers"},
		{"path": "/v1/cloud/servers/../ssh"},
		{"path": "/v1/cloud/servers/%2e%2e/ssh"},
		{"path": "/v1/cloud/servers/abc"},
		{"path": "/v1/cloud/servers/0"},
		{"path": "/v1/cloud/servers/5/power/on"}, // documented, but not as GET
		{"path": "/v1/unknown"},
		{"path": "/v2/cloud/servers"},
		{"path": "/v1/cloud/ssh/random"},                                // generates a private key
		{"path": "/v1/live/service/signing-key"},                        // secret
		{"path": "/v1/cloud/servers/5/access/vnc"},                      // console credential
		{"path": "/v1/cdn/ng/domains/12/send-confirm-code"},             // sends an SMS
		{"path": "/v1/cdn/ng/domains", "query": map[string]any{"x": 1}}, // undocumented query
		{"path": "/v1/object-storage/buckets"},                          // required query missing
		{"path": "/v1/object-storage/buckets?datacenter_id=2", "query": map[string]any{"datacenter_id": 2}},
		{"path": "/v1/cloud/servers#x"},
		{"path": ""},
	}
	for _, args := range bad {
		if text, isErr := call(t, cs, "api_get", args); !isErr {
			t.Errorf("api_get %v accepted: %s", args, text)
		}
	}
	if n := len(f.requests()); n != 0 {
		t.Fatalf("rejected api_get calls made %d HTTP requests: %+v", n, f.requests())
	}

	// list_api_paths works offline and agrees with api_get.
	text, isErr := call(t, cs, "list_api_paths", map[string]any{"product": "storage"})
	if isErr || !strings.Contains(text, "/v1/object-storage/buckets") || strings.Contains(text, "/v1/cdn/") {
		t.Errorf("list_api_paths = %s", text)
	}
	text, _ = call(t, cs, "list_api_paths", nil)
	if strings.Contains(text, "signing-key") || strings.Contains(text, "ssh/random") {
		t.Errorf("list_api_paths must not offer denied paths")
	}
}

func TestAPIErrors(t *testing.T) {
	f := newFakeAPI(t)
	f.reply("POST /api/v1/cdn/ng/domains/7/dns", 403, `{"success":false,"message":"This API token has no access to this part.","data":[]}`)
	f.reply("GET /api/v1/cloud/servers", 401, `{"success":false,"message":"Please provide a valid token","data":{"token":"`+testToken+`"}}`)
	f.reply("PUT /api/v1/cloud/servers/5/power/on", 200, `{"success":false,"message":"Your balance is not enough","data":[]}`)
	f.reply("GET /api/v1/cdn/ng/domains/7", 422, `{"message":"The given data was invalid.","errors":{"domain_id":["bad id `+testToken+`"]}}`)
	f.reply("GET /api/v1/cloud/volumes", 502, `<html><body>Bad gateway</body></html>`)
	cs := connect(t, f, Options{}, nil)

	cases := []struct {
		tool string
		args map[string]any
		want []string
	}{
		{"create_dns_record", map[string]any{"domain_id": 7, "type": "A", "name": "www", "ttl": 120, "destination": "1.2.3.4"},
			[]string{"HTTP 403", "This API token has no access", "read-only"}},
		{"list_servers", nil, []string{"HTTP 401", "Please provide a valid token", EnvAPIToken}},
		{"server_power", map[string]any{"server_id": 5, "action": "start"}, []string{"HTTP 200", "balance is not enough"}},
		{"get_domain", map[string]any{"domain_id": 7}, []string{"HTTP 422", "The given data was invalid", "domain_id"}},
		{"list_volumes", nil, []string{"HTTP 502", "HTML error page"}},
	}
	for _, c := range cases {
		text, isErr := call(t, cs, c.tool, c.args)
		if !isErr {
			t.Errorf("%s: expected an error, got %s", c.tool, text)
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s: error %q lacks %q", c.tool, text, w)
			}
		}
		if strings.Contains(text, testToken) {
			t.Errorf("%s: the token leaked into the result: %s", c.tool, text)
		}
	}
}

func TestNoTokenAndTimeout(t *testing.T) {
	f := newFakeAPI(t)
	base, _ := NormalizeBaseURL(f.srv.URL)
	cs := connect(t, f, Options{Credentials: Credentials{BaseURL: base}}, nil)
	text, isErr := call(t, cs, "list_domains", nil)
	if !isErr || !strings.Contains(text, EnvAPIToken) || len(f.requests()) != 0 {
		t.Errorf("no token: %s (error %v, %d requests)", text, isErr, len(f.requests()))
	}

	block := make(chan struct{})
	defer close(block)
	f.handle("GET /api/v1/cloud/servers", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	})
	cs = connect(t, f, Options{Timeout: 100 * time.Millisecond}, nil)
	start := time.Now()
	text, isErr = call(t, cs, "list_servers", nil)
	if !isErr || !strings.Contains(text, "timed out") || time.Since(start) > 5*time.Second {
		t.Errorf("timeout: %s (error %v) after %v", text, isErr, time.Since(start))
	}
}

func TestSecretsRedacted(t *testing.T) {
	f := newFakeAPI(t)
	f.reply("GET /api/v1/live/service/streamkeys", 200, `{"success":true,"message":"ok","data":[{"id":42,"key":"0123456789abcdef0123456789abcdef01234567","streamkey":"0123456789abcdef0123456789abcdef01234567",
		"passcode":"1234","srt_link":"srt://push:9000?streamid=#!::r=live/0123,m=publish","watch_token":"a1b2c3d4e5f6","label":"main","secrets_redacted":false}]}`)
	f.reply("GET /api/v1/object-storage/keys", 200, `{"success":true,"message":"ok","data":{"keys":[{"id":"primary","access_key":"AKIAEXAMPLE","secret_key":"SECRET123"}],"secrets_redacted":false}}`)
	f.reply("GET /api/v1/cloud/ssh", 200, `{"success":true,"message":"ok","data":[{"id":969,"name":"mykey","key":"ssh-rsa AAAAB3Nza"}]}`)
	f.reply("GET /api/v1/cloud/servers/5", 200, `{"success":true,"message":"ok","data":{"id":5,"default_password":"hunter2","name":"web"}}`)
	cs := connect(t, f, Options{}, nil)

	text, _ := call(t, cs, "api_get", map[string]any{"path": "/v1/live/service/streamkeys"})
	for _, leak := range []string{"0123456789abcdef", "1234", "srt://"} {
		if strings.Contains(text, leak) {
			t.Errorf("stream key secret %q leaked: %s", leak, text)
		}
	}
	if !strings.Contains(text, "a1b2c3d4e5f6") || !strings.Contains(text, `"label":"main"`) {
		t.Errorf("public fields must stay: %s", text)
	}
	text, _ = call(t, cs, "api_get", map[string]any{"path": "/v1/object-storage/keys", "query": map[string]any{"datacenter_id": 1}})
	if strings.Contains(text, "SECRET123") || !strings.Contains(text, "AKIAEXAMPLE") {
		t.Errorf("storage keys: %s", text)
	}
	text, _ = call(t, cs, "list_ssh_keys", nil)
	if !strings.Contains(text, "ssh-rsa AAAAB3Nza") {
		t.Errorf("SSH public keys are not secrets: %s", text)
	}
	text, _ = call(t, cs, "get_server", map[string]any{"server_id": 5})
	if strings.Contains(text, "hunter2") {
		t.Errorf("password leaked: %s", text)
	}
}

// TestRawJSONRPC drives the server with raw newline-delimited JSON-RPC over
// pipes, the way an MCP client talks to `mizban mcp` on stdio.
func TestRawJSONRPC(t *testing.T) {
	f := newFakeAPI(t)
	f.reply("GET /api/v1/cloud/servers", 200, `{"success":true,"message":"ok","data":[{"id":5,"name":"web","status":"ON"}]}`)
	base, _ := NormalizeBaseURL(f.srv.URL)
	server, err := NewServer(Options{Version: "9.9.9", ReadOnly: true, Credentials: Credentials{Token: testToken, BaseURL: base}})
	if err != nil {
		t.Fatal(err)
	}
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, &sdk.IOTransport{Reader: serverR, Writer: serverW}) }()
	defer func() {
		cancel()
		_ = clientW.Close()
		<-done
	}()

	out := bufio.NewScanner(clientR)
	out.Buffer(make([]byte, 0, 1<<20), 1<<22)
	send := func(line string) {
		t.Helper()
		if _, err := io.WriteString(clientW, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	recv := func() map[string]any {
		t.Helper()
		if !out.Scan() {
			t.Fatalf("no response: %v", out.Err())
		}
		var m map[string]any
		if err := json.Unmarshal(out.Bytes(), &m); err != nil {
			t.Fatalf("not JSON on stdout: %q", out.Text())
		}
		return m
	}

	// Version negotiation: a supported version is kept, an unknown one is
	// answered with a version the server supports.
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01","capabilities":{},"clientInfo":{"name":"raw","version":"0"}}}`)
	res := recv()["result"].(map[string]any)
	if v := res["protocolVersion"].(string); v == "1999-01-01" || !slices.Contains(sdk.SupportedProtocolVersions(), v) {
		t.Errorf("negotiated version %q", v)
	}
	if res["serverInfo"].(map[string]any)["version"] != "9.9.9" || res["instructions"] == "" {
		t.Errorf("initialize result %v", res)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	send(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if m := recv(); m["id"] != 2.0 || m["error"] != nil {
		t.Errorf("ping: %v", m)
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	tools := recv()["result"].(map[string]any)["tools"].([]any)
	for _, tool := range tools {
		tm := tool.(map[string]any)
		if tm["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("--read-only listed %v", tm["name"])
		}
	}
	send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_servers","arguments":{}}}`)
	m := recv()
	content := m["result"].(map[string]any)["content"].([]any)[0].(map[string]any)
	if content["text"] != `[{"id":5,"name":"web","status":"ON"}]` {
		t.Errorf("tools/call: %v", m)
	}
	send(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"delete_dns_record","arguments":{"domain_id":1,"record_id":2,"confirm":true}}}`)
	if m := recv(); m["error"] == nil && m["result"].(map[string]any)["isError"] != true {
		t.Errorf("a write tool must not be callable in --read-only mode: %v", m)
	}
}
