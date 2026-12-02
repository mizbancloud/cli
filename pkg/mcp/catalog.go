package mcp

// catalog_gen.go is generated from the OpenAPI specs; pass -specs with a
// local directory to regenerate from a checkout of the docs.
//go:generate go run ./internal/gencatalog -specs https://docs.mizbancloud.com/openapi -out catalog_gen.go

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// endpoint is one documented operation of the MizbanCloud API.
type endpoint struct {
	Product string // cdn, cloud, storage, live
	Method  string
	Path    string // template relative to the API root, e.g. /v1/cloud/servers/{server_id}
	Summary string
	Query   []queryParam
	Text    bool // answers text/plain
	Binary  bool // answers raw bytes
}

type queryParam struct {
	Name     string
	Required bool
}

// apiGetDenied are documented GET endpoints that api_get refuses, with the
// reason given to the agent. They are not plain reads.
var apiGetDenied = map[string]string{
	"/v1/cdn/ng/domains/{domain_id}/send-confirm-code": "it sends an SMS confirmation code for deleting a domain",
	"/v1/cloud/ssh/random":                             "it generates a new SSH key pair including its private key",
	"/v1/cloud/servers/{server_id}/access/vnc":         "it returns a console access URL, which is a credential",
	"/v1/live/service/signing-key":                     "it returns the secure-link signing secret",
	"/v1/live/service/file/{sha1_slug}":                "it returns raw file bytes, not JSON",
}

var (
	intSegment    = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	stringSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// findEndpoint returns the catalog entry for method and a template path.
func findEndpoint(method, template string) (endpoint, bool) {
	for _, e := range catalog {
		if e.Method == method && e.Path == template {
			return e, true
		}
	}
	return endpoint{}, false
}

// matchTemplate reports whether a concrete path matches a template.
func matchTemplate(template, path string) bool {
	ts := strings.Split(strings.Trim(template, "/"), "/")
	ps := strings.Split(strings.Trim(path, "/"), "/")
	if len(ts) != len(ps) {
		return false
	}
	for i, t := range ts {
		if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
			re := stringSegment
			if pathParamKinds[t[1:len(t)-1]] == "int" {
				re = intSegment
			}
			if !re.MatchString(ps[i]) || strings.Contains(ps[i], "..") {
				return false
			}
			continue
		}
		if t != ps[i] {
			return false
		}
	}
	return true
}

// normalizeAPIPath cleans an agent-supplied path and splits off a query
// string. Accepted forms: /v1/..., /api/v1/... (with an optional ?query).
func normalizeAPIPath(raw string) (string, url.Values, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil, fmt.Errorf("path is required")
	}
	if strings.Contains(p, "://") || strings.HasPrefix(p, "//") {
		return "", nil, fmt.Errorf("path must be an API path such as /v1/cdn/ng/domains, not a URL")
	}
	if strings.ContainsAny(p, "#\\%\r\n\t ") {
		return "", nil, fmt.Errorf("path contains characters that are not allowed (#, \\, %%, whitespace)")
	}
	var q url.Values
	if i := strings.IndexByte(p, '?'); i >= 0 {
		var err error
		if q, err = url.ParseQuery(p[i+1:]); err != nil {
			return "", nil, fmt.Errorf("invalid query string: %v", err)
		}
		p = p[:i]
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if strings.HasPrefix(p, "/api/v1/") {
		p = strings.TrimPrefix(p, "/api")
	}
	if len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	if !strings.HasPrefix(p, "/v1/") {
		return "", nil, fmt.Errorf("path must start with /v1/ (or /api/v1/), e.g. /v1/cloud/servers")
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", nil, fmt.Errorf("path contains an empty or relative segment")
		}
	}
	return p, q, nil
}

// resolveAPIGet validates an api_get request against the documented GET
// endpoints and returns the endpoint, the clean path and the query.
func resolveAPIGet(rawPath string, args map[string]any) (endpoint, string, url.Values, error) {
	p, q, err := normalizeAPIPath(rawPath)
	if err != nil {
		return endpoint{}, "", nil, err
	}
	var ep endpoint
	found := false
	// Literal templates win over parameterised ones (e.g. /v1/cloud/ssh/random
	// over /v1/cloud/ssh/{ssh_id}).
	for _, literal := range []bool{true, false} {
		for _, e := range catalog {
			if e.Method != "GET" || strings.Contains(e.Path, "{") == literal {
				continue
			}
			if matchTemplate(e.Path, p) {
				ep, found = e, true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return endpoint{}, "", nil, fmt.Errorf("%s is not a documented MizbanCloud GET endpoint; call list_api_paths to see the allowed paths", p)
	}
	if reason, ok := apiGetDenied[ep.Path]; ok {
		return endpoint{}, "", nil, fmt.Errorf("api_get does not call %s: %s", ep.Path, reason)
	}

	if q == nil {
		q = url.Values{}
	}
	for k, v := range args {
		if q.Has(k) {
			return endpoint{}, "", nil, fmt.Errorf("query parameter %q is given twice", k)
		}
		s, err := queryValue(v)
		if err != nil {
			return endpoint{}, "", nil, fmt.Errorf("query parameter %q: %v", k, err)
		}
		q.Set(k, s)
	}
	allowed := map[string]bool{}
	var names []string
	for _, qp := range ep.Query {
		allowed[qp.Name] = true
		names = append(names, qp.Name)
		if qp.Required && q.Get(qp.Name) == "" {
			return endpoint{}, "", nil, fmt.Errorf("%s requires the query parameter %q", ep.Path, qp.Name)
		}
	}
	for k, vs := range q {
		if !allowed[k] {
			if len(names) == 0 {
				return endpoint{}, "", nil, fmt.Errorf("%s takes no query parameters (got %q)", ep.Path, k)
			}
			return endpoint{}, "", nil, fmt.Errorf("%s does not document the query parameter %q (allowed: %s)", ep.Path, k, strings.Join(names, ", "))
		}
		if len(vs) != 1 {
			return endpoint{}, "", nil, fmt.Errorf("query parameter %q is given more than once", k)
		}
		if len(vs[0]) > 8192 {
			return endpoint{}, "", nil, fmt.Errorf("query parameter %q is too long", k)
		}
	}
	return ep, p, q, nil
}

func queryValue(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case bool:
		if x {
			return "1", nil
		}
		return "0", nil
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	case json.Number:
		return x.String(), nil
	case int:
		return strconv.Itoa(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	}
	return "", fmt.Errorf("must be a string, number or boolean")
}

// apiPathInfo is one row of list_api_paths.
type apiPathInfo struct {
	Product string   `json:"product"`
	Path    string   `json:"path"`
	Summary string   `json:"summary"`
	Query   []string `json:"query,omitempty"` // "name" or "name (required)"
	Note    string   `json:"note,omitempty"`
}

func listAPIGetPaths(product string) []apiPathInfo {
	var out []apiPathInfo
	for _, e := range catalog {
		if e.Method != "GET" || (product != "" && e.Product != product) {
			continue
		}
		if _, denied := apiGetDenied[e.Path]; denied {
			continue
		}
		info := apiPathInfo{Product: e.Product, Path: e.Path, Summary: e.Summary}
		for _, q := range e.Query {
			s := q.Name
			if q.Required {
				s += " (required)"
			}
			info.Query = append(info.Query, s)
		}
		if e.Text {
			info.Note = "returns plain text"
		}
		out = append(out, info)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Product != out[j].Product {
			return out[i].Product < out[j].Product
		}
		return out[i].Path < out[j].Path
	})
	return out
}
