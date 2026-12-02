package mcp

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Environment variables read by the MCP server. They win over the CLI config
// file (~/.mizbancloud/config.yaml, written by `mizban login`).
const (
	EnvAPIToken = "MIZBANCLOUD_API_TOKEN"
	EnvAPIURL   = "MIZBANCLOUD_API_URL"

	// Older names, documented for the CLI. Read after the MIZBANCLOUD_* ones.
	legacyEnvAPIToken = "MIZBAN_API_TOKEN"
	legacyEnvBaseURL  = "MIZBAN_BASE_URL"
)

// DefaultAPIURL is the API root used when nothing else is configured.
const DefaultAPIURL = "https://auth.mizbancloud.com/api"

// Credentials is the resolved token and API root of the MCP server.
type Credentials struct {
	Token string
	// BaseURL is the API root, e.g. https://auth.mizbancloud.com/api.
	// Endpoint paths (/v1/cdn/ng/domains, ...) are appended to it.
	BaseURL string
	// TokenSource names where the token came from, for the startup log.
	// It never contains the token itself.
	TokenSource string
}

// ResolveCredentials picks the token and API root. Order: MIZBANCLOUD_API_*,
// then MIZBAN_API_TOKEN / MIZBAN_BASE_URL, then the CLI config values, then
// the default URL. A missing token is not an error: the server still starts
// and every tool call explains how to configure one.
func ResolveCredentials(getenv func(string) string, configToken, configBaseURL string) (Credentials, error) {
	var c Credentials
	switch {
	case strings.TrimSpace(getenv(EnvAPIToken)) != "":
		c.Token, c.TokenSource = getenv(EnvAPIToken), "env "+EnvAPIToken
	case strings.TrimSpace(getenv(legacyEnvAPIToken)) != "":
		c.Token, c.TokenSource = getenv(legacyEnvAPIToken), "env "+legacyEnvAPIToken
	case strings.TrimSpace(configToken) != "":
		c.Token, c.TokenSource = configToken, "CLI config file"
	}
	c.Token = cleanToken(c.Token)

	raw := DefaultAPIURL
	for _, v := range []string{getenv(EnvAPIURL), getenv(legacyEnvBaseURL), configBaseURL} {
		if strings.TrimSpace(v) != "" {
			raw = v
			break
		}
	}
	base, err := NormalizeBaseURL(raw)
	if err != nil {
		return Credentials{}, err
	}
	c.BaseURL = base
	return c, nil
}

// cleanToken trims whitespace and a pasted "Bearer " prefix.
func cleanToken(t string) string {
	t = strings.TrimSpace(t)
	if len(t) > 7 && strings.EqualFold(t[:7], "bearer ") {
		t = strings.TrimSpace(t[7:])
	}
	return t
}

// NormalizeBaseURL validates the API root and brings it to the form
// https://host[/prefix]/api. "https://auth.mizbancloud.com",
// ".../api" and ".../api/v1" are all accepted. The token is only ever sent
// over https, or over http to a loopback address (local testing).
func NormalizeBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid MizbanCloud API URL %q: expected something like %s", raw, DefaultAPIURL)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid MizbanCloud API URL %q: credentials, query and fragment are not allowed", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return "", fmt.Errorf("refusing to send the API token over plain http to %s: use https", u.Host)
		}
	default:
		return "", fmt.Errorf("invalid MizbanCloud API URL %q: scheme must be https", raw)
	}
	p := strings.TrimRight(u.Path, "/")
	p = strings.TrimSuffix(p, "/v1")
	if !strings.HasSuffix(p, "/api") {
		p += "/api"
	}
	u.Path, u.RawPath = p, ""
	return u.String(), nil
}

func isLoopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
