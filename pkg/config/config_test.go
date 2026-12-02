package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// useTempConfig points the config file to a temp dir and clears the
// environment overrides.
func useTempConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(EnvConfig, path)
	t.Setenv(EnvToken, "")
	t.Setenv(EnvAPIURL, "")
	return path
}

func TestPathHonoursEnv(t *testing.T) {
	path := useTempConfig(t)
	if got := Path(); got != path {
		t.Fatalf("Path() = %q, want %q", got, path)
	}
}

func TestLoadMissingFileIsEmpty(t *testing.T) {
	useTempConfig(t)
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Token != "" || c.BaseURL != "" {
		t.Fatalf("expected empty config, got %+v", c)
	}
	if tok, src := c.EffectiveToken(); tok != "" || src != SourceNone {
		t.Fatalf("EffectiveToken = %q,%q; want empty", tok, src)
	}
	if u, src := c.EffectiveBaseURL(); u != DefaultBaseURL || src != SourceDefault {
		t.Fatalf("EffectiveBaseURL = %q,%q; want default", u, src)
	}
}

func TestTokenPrecedence(t *testing.T) {
	useTempConfig(t)
	c := &Config{Token: "file-token"}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}

	c = GetConfig()
	if tok, src := c.EffectiveToken(); tok != "file-token" || src != SourceFile {
		t.Fatalf("without env: got %q,%q; want file-token,config", tok, src)
	}

	t.Setenv(EnvToken, "  env-token  ")
	if tok, src := c.EffectiveToken(); tok != "env-token" || src != SourceEnv {
		t.Fatalf("with env: got %q,%q; want env-token,env", tok, src)
	}
	if !c.IsLoggedIn() {
		t.Fatal("IsLoggedIn should be true")
	}
}

func TestBaseURLPrecedence(t *testing.T) {
	useTempConfig(t)
	c := &Config{BaseURL: "https://file.example/api/"}

	if u, src := c.EffectiveBaseURL(); u != "https://file.example/api" || src != SourceFile {
		t.Fatalf("file: got %q,%q", u, src)
	}

	t.Setenv(EnvAPIURL, "http://127.0.0.1:9999/api/")
	if u, src := c.EffectiveBaseURL(); u != "http://127.0.0.1:9999/api" || src != SourceEnv {
		t.Fatalf("env: got %q,%q", u, src)
	}
}

func TestSaveNeverPersistsEnvironment(t *testing.T) {
	path := useTempConfig(t)
	t.Setenv(EnvToken, "env-secret-token")
	t.Setenv(EnvAPIURL, "http://env.example/api")

	c := GetConfig()
	if err := c.SetBaseURL("https://saved.example/api"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "env-secret-token") || strings.Contains(string(data), "env.example") {
		t.Fatalf("environment values leaked into config file:\n%s", data)
	}
	if !strings.Contains(string(data), "saved.example") {
		t.Fatalf("saved value missing:\n%s", data)
	}
}

func TestSaveUsesPrivatePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	path := useTempConfig(t)
	if err := (&Config{Token: "x"}).Save(); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", st.Mode().Perm())
	}
}

func TestInvalidConfigDoesNotEchoContent(t *testing.T) {
	path := useTempConfig(t)
	if err := os.WriteFile(path, []byte("just-a-secret-token-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load()
	if err == nil {
		t.Fatal("expected an error for a non-mapping YAML document")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("error leaks file content: %v", err)
	}
}

func TestLogoutKeepsBaseURL(t *testing.T) {
	useTempConfig(t)
	c := &Config{Token: "t", BaseURL: "https://x.example/api"}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if err := c.Logout(); err != nil {
		t.Fatal(err)
	}
	c2, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c2.Token != "" || c2.BaseURL != "https://x.example/api" {
		t.Fatalf("after logout: %+v", c2)
	}
}

func TestVersionString(t *testing.T) {
	oldV, oldC, oldD := Version, Commit, BuildDate
	t.Cleanup(func() { Version, Commit, BuildDate = oldV, oldC, oldD })

	Version, Commit, BuildDate = "v1.2.3", "0123456789abcdef", "2026-12-01T10:00:00Z"
	got := VersionString()
	want := "v1.2.3 (commit 0123456789ab, built 2026-12-01T10:00:00Z)"
	if got != want {
		t.Fatalf("VersionString() = %q, want %q", got, want)
	}
}
