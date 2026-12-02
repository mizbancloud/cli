package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"github.com/mizbancloud/cli/pkg/api"
	"github.com/mizbancloud/cli/pkg/config"
	"github.com/mizbancloud/cli/pkg/confirm"
)

const envToken = "env-token-abcdef123456"

// fakeAPI is an httptest server standing in for the MizbanCloud API.
type fakeAPI struct {
	mu       sync.Mutex
	requests []string
	auth     []string
	status   int
	body     string
}

func (f *fakeAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// newFakeAPI starts a fake API and points the CLI at it through the
// environment. The config file lives in a temp dir.
func newFakeAPI(t *testing.T, status int, body string) *fakeAPI {
	t.Helper()
	f := &fakeAPI{status: status, body: body}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		status, body := f.status, f.body
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.yaml"))
	t.Setenv(config.EnvAPIURL, srv.URL+"/api")
	t.Setenv(config.EnvToken, envToken)
	return f
}

// runCLI runs the CLI in-process. stdout is captured at the os.Stdout level so
// that stray fmt.Print calls are caught too.
func runCLI(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		io.Copy(&out, r)
		close(done)
	}()

	var errBuf bytes.Buffer
	code = Run(args, strings.NewReader(stdin), w, &errBuf)

	os.Stdout = orig
	w.Close()
	<-done
	r.Close()
	return code, out.String(), errBuf.String()
}

// destructiveInvocations lists one invocation of every command that must ask
// for confirmation.
var destructiveInvocations = [][]string{
	{"server", "delete", "5"},
	{"server", "power", "off", "5"},
	{"server", "power", "reboot", "5"},
	{"server", "power", "restart", "5"},
	{"server", "rebuild", "5", "--os", "ubuntu-22.04"},
	{"server", "rescue", "enable", "5"},
	{"server", "rescue", "disable", "5"},
	{"volume", "delete", "5"},
	{"volume", "detach", "5", "--server", "1"},
	{"snapshot", "delete", "5"},
	{"ssh-key", "delete", "5"},
	{"firewall", "delete", "5"},
	{"firewall", "rule", "delete", "5"},
	{"firewall", "detach", "5", "--server", "1"},
	{"network", "delete", "5"},
	{"network", "detach", "5", "--server", "1"},
	{"domain", "delete", "5"},
	{"dns", "delete", "5", "--domain", "1"},
	{"dns", "custom-ns", "delete", "--domain", "1"},
	{"dns", "dnssec", "disable", "--domain", "1"},
	{"ssl", "delete", "5", "--domain", "1"},
	{"ssl", "detach", "--domain", "1", "--records", "2,3"},
	{"ssl", "detach-default", "--domain", "1"},
	{"cache", "purge", "--domain", "1", "--all"},
	{"waf", "firewall", "unblock-ip", "--domain", "1", "--ip", "192.0.2.1"},
	{"waf", "firewall", "unblock-country", "--domain", "1", "--country", "CN"},
	{"access-rules", "remove-ip", "--domain", "1", "--ip", "192.0.2.1"},
	{"access-rules", "remove-country", "--domain", "1", "--country", "CN"},
	{"cluster", "delete", "--domain", "1", "--cluster", "2"},
	{"cluster", "server", "delete", "--domain", "1", "--cluster", "2", "--server", "3"},
	{"cluster", "unassign", "--domain", "1", "--cluster", "2", "--path", "3"},
	{"page-rules", "delete-path", "5", "--domain", "1"},
	{"page-rules", "delete-rule", "--domain", "1", "--path", "2", "--type", "cache"},
	{"custom-pages", "delete", "--domain", "1", "--page", "e403waf"},
	{"log-forwarder", "delete", "5", "--domain", "1"},
	{"profile", "api-keys", "delete", "5"},
}

func TestDestructiveCommandsRefuseWithoutYes(t *testing.T) {
	for _, args := range destructiveInvocations {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			api := newFakeAPI(t, 200, `{"success":true,"data":null}`)

			// Piped stdin (even containing "yes") is never taken as consent.
			code, stdout, stderr := runCLI(t, "yes\n", args...)
			if code != ExitNotConfirmed {
				t.Fatalf("exit code = %d, want %d; stderr=%s", code, ExitNotConfirmed, stderr)
			}
			if api.count() != 0 {
				t.Fatalf("API called without confirmation: %v", api.requests)
			}
			if !strings.Contains(stderr, "re-run with --yes after the user confirmed") {
				t.Fatalf("stderr = %q", stderr)
			}
			if stdout != "" {
				t.Fatalf("stdout should be empty, got %q", stdout)
			}

			for _, flag := range []string{"--yes", "-f"} {
				code, _, stderr = runCLI(t, "", append(args, flag)...)
				if code != ExitOK {
					t.Fatalf("with %s: exit code = %d; stderr=%s", flag, code, stderr)
				}
			}
			if api.count() != 2 {
				t.Fatalf("expected 2 API calls with --yes/-f, got %v", api.requests)
			}
		})
	}
}

// TestEveryDestructiveCommandIsTested keeps destructiveInvocations in sync
// with the commands that call confirm.AddFlags.
func TestEveryDestructiveCommandIsTested(t *testing.T) {
	root := NewRootCmd()
	tested := map[string]bool{}
	for _, args := range destructiveInvocations {
		cmd, _, err := root.Find(args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !confirm.IsDestructive(cmd) {
			t.Errorf("%q is in the test list but not marked destructive", cmd.CommandPath())
		}
		tested[cmd.CommandPath()] = true
	}

	var missing []string
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if confirm.IsDestructive(c) && !tested[c.CommandPath()] {
			missing = append(missing, c.CommandPath())
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("destructive commands without a test invocation: %v", missing)
	}
}

func TestPurgeByURLNeedsNoConfirmation(t *testing.T) {
	api := newFakeAPI(t, 200, `{"success":true,"data":null}`)
	code, _, stderr := runCLI(t, "", "cache", "purge", "--domain", "1", "--url", "https://example.com/a")
	if code != ExitOK || api.count() != 1 {
		t.Fatalf("exit=%d calls=%d stderr=%s", code, api.count(), stderr)
	}
}

// readInvocations are list/get/show commands; in json mode they must print
// exactly the API data on stdout.
var readInvocations = [][]string{
	{"server", "list"}, {"server", "get", "5"}, {"server", "logs", "5"}, {"server", "vnc", "5"}, {"server", "reports", "5"},
	{"volume", "list"}, {"volume", "get", "5"},
	{"snapshot", "list"}, {"snapshot", "get", "5"},
	{"ssh-key", "list"}, {"ssh-key", "get", "5"},
	{"firewall", "list"},
	{"network", "list"},
	{"domain", "list"}, {"domain", "get", "5"}, {"domain", "usage", "5"}, {"domain", "whois", "5"}, {"domain", "reports", "--domain", "5"},
	{"dns", "list", "--domain", "1"}, {"dns", "get", "5", "--domain", "1"}, {"dns", "proxiable", "--domain", "1"},
	{"dns", "export", "--domain", "1"}, {"dns", "custom-ns", "get", "--domain", "1"}, {"dns", "dnssec", "status", "--domain", "1"},
	{"ssl", "list", "--domain", "1"}, {"ssl", "status", "--domain", "1"}, {"ssl", "info", "--domain", "1"},
	{"cache", "status", "--domain", "1"},
	{"waf", "status", "--domain", "1"}, {"waf", "layers", "--domain", "1"}, {"waf", "rules", "list", "--domain", "1"}, {"waf", "rules", "disabled", "--domain", "1"},
	{"access-rules", "status", "--domain", "1"},
	{"ddos", "status", "--domain", "1"},
	{"ratelimit", "status", "--domain", "1"},
	{"cluster", "list", "--domain", "1"}, {"cluster", "assignments", "--domain", "1"},
	{"page-rules", "list", "--domain", "1"},
	{"custom-pages", "get", "--domain", "1"},
	{"log-forwarder", "list", "--domain", "1"},
	{"plan", "list"},
	{"ticket", "list"}, {"ticket", "get", "5"}, {"ticket", "departments"},
	{"profile", "show"},
	{"profile", "api-keys", "list"},
}

func TestReadCommandsJSONOutput(t *testing.T) {
	const data = `[{"id":1,"name":"alpha <b>"}]`
	for _, args := range readInvocations {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			newFakeAPI(t, 200, `{"success":true,"message":"ok","data":`+data+`}`)
			code, stdout, stderr := runCLI(t, "", append(args, "-o", "json")...)
			if code != ExitOK {
				t.Fatalf("exit %d, stderr=%s", code, stderr)
			}
			var got, want any
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("stdout is not a single JSON document: %v\n%s", err, stdout)
			}
			json.Unmarshal([]byte(data), &want)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("stdout = %s, want %s", stdout, data)
			}
		})
	}
}

func TestMutationJSONOutput(t *testing.T) {
	newFakeAPI(t, 200, `{"success":true,"message":"done","data":{"id":9}}`)
	code, stdout, stderr := runCLI(t, "", "volume", "create", "--name", "data", "-o", "json")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var res struct {
		Success bool           `json:"success"`
		Message string         `json:"message"`
		Data    map[string]int `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	if !res.Success || res.Data["id"] != 9 || res.Message == "" {
		t.Fatalf("unexpected result %+v", res)
	}
}

func TestDestructiveJSONOutputWithYes(t *testing.T) {
	newFakeAPI(t, 200, `{"success":true,"data":null}`)
	code, stdout, stderr := runCLI(t, "", "server", "delete", "5", "--yes", "-o", "json")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "{\n  \"success\": true,\n  \"message\": \"Server deleted successfully\"\n}" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	newFakeAPI(t, 200, `{"success":true}`)
	cases := [][]string{
		{"no-such-command"},
		{"server", "no-such-subcommand"},
		{"server", "list", "--no-such-flag"},
		{"server", "get"}, // missing argument
		{"dns", "list"},   // missing required --domain
		{"server", "list", "-o", "yaml"},
		{"cache", "purge", "--domain", "1"}, // needs --all or --url
		{"login", "--token", "x", "--token-stdin"},
	}
	for _, args := range cases {
		code, stdout, stderr := runCLI(t, "", args...)
		if code != ExitUsage {
			t.Errorf("%v: exit %d, want %d (stderr=%s)", args, code, ExitUsage, stderr)
		}
		if stdout != "" {
			t.Errorf("%v: stdout should be empty, got %q", args, stdout)
		}
	}
}

func TestGroupWithoutSubcommandShowsHelp(t *testing.T) {
	newFakeAPI(t, 200, `{"success":true}`)
	code, stdout, _ := runCLI(t, "", "server")
	if code != ExitOK || !strings.Contains(stdout, "Available Commands") {
		t.Fatalf("exit %d, stdout=%q", code, stdout)
	}
}

func TestAPIErrorExitCodes(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   int
		want   []string
	}{
		{401, `{"message":"Unauthenticated."}`, ExitAuth, []string{"HTTP 401", "MIZBANCLOUD_API_TOKEN", "mizban login"}},
		{403, `{"message":"read-only token"}`, ExitAuth, []string{"HTTP 403", "read-only token"}},
		{404, `{"success":false,"message":"Server not found"}`, ExitNotFound, []string{"HTTP 404", "Server not found"}},
		{422, `{"success":false,"message":"Invalid data","errors":{"name":["is required"]}}`, ExitError, []string{"HTTP 422", "name: is required"}},
		{429, `{"message":"Too Many Attempts."}`, ExitRateLimited, []string{"HTTP 429"}},
		{500, `{"message":"Server Error"}`, ExitError, []string{"HTTP 500", "Server Error"}},
	}
	for _, tc := range cases {
		newFakeAPI(t, tc.status, tc.body)
		code, stdout, stderr := runCLI(t, "", "server", "list")
		if code != tc.code {
			t.Errorf("HTTP %d: exit %d, want %d", tc.status, code, tc.code)
		}
		if stdout != "" {
			t.Errorf("HTTP %d: stdout should be empty, got %q", tc.status, stdout)
		}
		for _, w := range tc.want {
			if !strings.Contains(stderr, w) {
				t.Errorf("HTTP %d: stderr %q does not contain %q", tc.status, stderr, w)
			}
		}
		if strings.Contains(stderr, envToken) {
			t.Errorf("HTTP %d: token leaked to stderr", tc.status)
		}
	}
}

func TestJSONModeErrorIsJSONOnStderr(t *testing.T) {
	newFakeAPI(t, 422, `{"success":false,"message":"Invalid data","errors":{"size":["too small"]}}`)
	code, stdout, stderr := runCLI(t, "", "volume", "create", "--name", "x", "-o", "json")
	if code != ExitError || stdout != "" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	var payload struct {
		Error struct {
			Message  string              `json:"message"`
			ExitCode int                 `json:"exit_code"`
			Status   int                 `json:"status"`
			Errors   map[string][]string `json:"errors"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &payload); err != nil {
		t.Fatalf("stderr is not JSON: %v\n%s", err, stderr)
	}
	if payload.Error.Status != 422 || payload.Error.ExitCode != ExitError || payload.Error.Errors["size"][0] != "too small" {
		t.Fatalf("unexpected payload %+v", payload)
	}
}

func TestNoTokenIsAuthError(t *testing.T) {
	api := newFakeAPI(t, 200, `{"success":true,"data":[]}`)
	t.Setenv(config.EnvToken, "")
	code, _, stderr := runCLI(t, "", "server", "list")
	if code != ExitAuth || api.count() != 0 {
		t.Fatalf("exit %d, calls %d", code, api.count())
	}
	if !strings.Contains(stderr, "MIZBANCLOUD_API_TOKEN") || !strings.Contains(stderr, "mizban login") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestEnvTokenOverridesSavedToken(t *testing.T) {
	api := newFakeAPI(t, 200, `{"success":true,"data":[]}`)
	if err := (&config.Config{Token: "saved-token"}).Save(); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLI(t, "", "server", "list"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if api.auth[0] != "Bearer "+envToken {
		t.Fatalf("Authorization = %q", api.auth[0])
	}

	t.Setenv(config.EnvToken, "")
	if code, _, stderr := runCLI(t, "", "server", "list"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if api.auth[1] != "Bearer saved-token" {
		t.Fatalf("Authorization = %q", api.auth[1])
	}
}

func TestLoginTokenStdin(t *testing.T) {
	api := newFakeAPI(t, 200, `{"success":true,"data":{"name":"Test User","email":"user@example.com"}}`)
	t.Setenv(config.EnvToken, "")
	const secret = "stdin-secret-token-987"

	code, stdout, stderr := runCLI(t, "\n  "+secret+"  \n", "login", "--token-stdin")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if api.auth[0] != "Bearer "+secret {
		t.Fatalf("Authorization = %q", api.auth[0])
	}
	if strings.Contains(stdout+stderr, secret) {
		t.Fatal("token printed")
	}
	if !strings.Contains(stdout, "Test User") {
		t.Fatalf("stdout = %q", stdout)
	}
	cfg, err := config.Load()
	if err != nil || cfg.Token != secret {
		t.Fatalf("token not saved: %+v %v", cfg, err)
	}
}

func TestLoginFailureDoesNotSaveOrPrintToken(t *testing.T) {
	newFakeAPI(t, 401, `{"message":"Unauthenticated."}`)
	t.Setenv(config.EnvToken, "")
	const secret = "bad-secret-token-555"

	code, stdout, stderr := runCLI(t, secret+"\n", "login", "--token-stdin")
	if code != ExitAuth {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if strings.Contains(stdout+stderr, secret) {
		t.Fatal("token printed")
	}
	if cfg, _ := config.Load(); cfg.Token != "" {
		t.Fatal("invalid token was saved")
	}
}

func TestLoginWithoutTokenOnPipeFails(t *testing.T) {
	newFakeAPI(t, 200, `{"success":true}`)
	code, _, stderr := runCLI(t, "", "login")
	if code == ExitOK || !strings.Contains(stderr, "--token-stdin") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestVersion(t *testing.T) {
	oldV, oldC, oldD := config.Version, config.Commit, config.BuildDate
	t.Cleanup(func() { config.Version, config.Commit, config.BuildDate = oldV, oldC, oldD })
	config.Version, config.Commit, config.BuildDate = "v9.8.7", "abc1234", "2026-12-01T00:00:00Z"

	code, stdout, _ := runCLI(t, "", "--version")
	if code != ExitOK || strings.TrimSpace(stdout) != "mizban v9.8.7 (commit abc1234, built 2026-12-01T00:00:00Z)" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}

	code, stdout, _ = runCLI(t, "", "version", "-o", "json")
	var info map[string]string
	if code != ExitOK || json.Unmarshal([]byte(stdout), &info) != nil || info["version"] != "v9.8.7" || info["commit"] != "abc1234" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
}

func TestExitCodeMapping(t *testing.T) {
	cases := map[error]int{
		nil:                                       ExitOK,
		errors.New("boom"):                        ExitError,
		&UsageError{Err: errors.New("bad")}:       ExitUsage,
		&confirm.Error{Action: "x"}:               ExitNotConfirmed,
		api.ErrNoToken:                            ExitAuth,
		&api.Error{StatusCode: 401}:               ExitAuth,
		&api.Error{StatusCode: 403}:               ExitAuth,
		&api.Error{StatusCode: 404}:               ExitNotFound,
		&api.Error{StatusCode: 429}:               ExitRateLimited,
		&api.Error{StatusCode: 500}:               ExitError,
		fmt.Errorf("wrapped: %w", api.ErrNoToken): ExitAuth,
	}
	for err, want := range cases {
		if got := ExitCode(err); got != want {
			t.Errorf("ExitCode(%v) = %d, want %d", err, got, want)
		}
	}
}
