// Command gencatalog writes pkg/mcp/catalog_gen.go from the MizbanCloud
// OpenAPI specs (cdn.json, cloud.json, storage.json, live.json).
//
//	go run ./internal/gencatalog -specs https://docs.mizbancloud.com/openapi -out catalog_gen.go
//	go run ./internal/gencatalog -specs ../Docusaurus/static/openapi -out catalog_gen.go
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type spec struct {
	file, product, server, prefix string
}

// prefix is what turns a spec path into a path below the API root
// https://auth.mizbancloud.com/api. cloud.json paths already carry /api/v1.
var specs = []spec{
	{"cdn.json", "cdn", "https://auth.mizbancloud.com/api/v1/cdn/ng", "/v1/cdn/ng"},
	{"cloud.json", "cloud", "https://auth.mizbancloud.com", ""},
	{"storage.json", "storage", "https://auth.mizbancloud.com/api/v1/object-storage", "/v1/object-storage"},
	{"live.json", "live", "https://auth.mizbancloud.com/api/v1/live/service", "/v1/live/service"},
}

var methods = []string{"get", "post", "put", "patch", "delete"}

type row struct {
	product, method, path, summary string
	query                          [][2]string // name, required
	text, binary                   bool
}

func main() {
	src := flag.String("specs", "https://docs.mizbancloud.com/openapi", "directory or base URL holding the four OpenAPI JSON files")
	out := flag.String("out", "catalog_gen.go", "output file")
	flag.Parse()

	var rows []row
	kinds := map[string]string{}
	for _, s := range specs {
		doc := load(*src, s.file)
		servers, _ := doc["servers"].([]any)
		if len(servers) == 0 || servers[0].(map[string]any)["url"] != s.server {
			log.Fatalf("%s: unexpected servers %v", s.file, doc["servers"])
		}
		res := func(v any) map[string]any {
			m, _ := v.(map[string]any)
			for m != nil && m["$ref"] != nil {
				var cur any = doc
				for _, part := range strings.Split(strings.TrimPrefix(m["$ref"].(string), "#/"), "/") {
					cur = cur.(map[string]any)[part]
				}
				m, _ = cur.(map[string]any)
			}
			return m
		}
		paths := doc["paths"].(map[string]any)
		for p, item := range paths {
			ops := item.(map[string]any)
			for _, m := range methods {
				op, ok := ops[m].(map[string]any)
				if !ok {
					continue
				}
				full := s.prefix + p
				if s.prefix == "" {
					full = strings.TrimPrefix(p, "/api")
				}
				if !strings.HasPrefix(full, "/v1/") {
					log.Fatalf("%s %s: path %s is not below /v1/", s.file, m, full)
				}
				r := row{product: s.product, method: strings.ToUpper(m), path: full}
				r.summary, _ = op["summary"].(string)
				r.summary = strings.TrimSpace(r.summary)

				seen := map[string]bool{}
				declared := map[string]bool{}
				var params []any
				if l, ok := ops["parameters"].([]any); ok {
					params = append(params, l...)
				}
				if l, ok := op["parameters"].([]any); ok {
					params = append(params, l...)
				}
				for _, pv := range params {
					pm := res(pv)
					in, name := pm["in"].(string), pm["name"].(string)
					switch in {
					case "query":
						if !seen[name] {
							seen[name] = true
							req, _ := pm["required"].(bool)
							r.query = append(r.query, [2]string{name, strconv.FormatBool(req)})
						}
					case "path":
						declared[name] = true
						kind := "string"
						if res(pm["schema"])["type"] == "integer" {
							kind = "int"
						}
						if prev, ok := kinds[name]; ok && prev != kind {
							log.Fatalf("path parameter %s is both %s and %s", name, prev, kind)
						}
						kinds[name] = kind
					}
				}
				for _, mm := range regexp.MustCompile(`\{(\w+)\}`).FindAllStringSubmatch(full, -1) {
					if !declared[mm[1]] {
						log.Fatalf("%s %s %s: path parameter %s is not declared", s.file, m, p, mm[1])
					}
				}
				if resp, ok := op["responses"].(map[string]any)["200"]; ok {
					if content, ok := res(resp)["content"].(map[string]any); ok && len(content) > 0 {
						jsonish, octet := false, false
						for ct := range content {
							jsonish = jsonish || strings.Contains(ct, "json")
							octet = octet || strings.Contains(ct, "octet")
						}
						if !jsonish {
							r.binary, r.text = octet, !octet
						}
					}
				}
				rows = append(rows, r)
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.product != b.product {
			return a.product < b.product
		}
		if a.path != b.path {
			return a.path < b.path
		}
		return methodIndex(a.method) < methodIndex(b.method)
	})

	var b bytes.Buffer
	b.WriteString(`// Code generated from the MizbanCloud OpenAPI specs (cdn.json, cloud.json,
// storage.json, live.json published at https://docs.mizbancloud.com/openapi/).
// DO NOT EDIT by hand: regenerate when the specs change.

package mcp

// pathParamKinds tells how each path parameter of the specs is typed:
// "int" parameters must be a positive whole number, "string" ones a
// single safe path segment.
var pathParamKinds = map[string]string{
`)
	var names []string
	for n := range kinds {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "%q: %q,\n", n, kinds[n])
	}
	b.WriteString(`}

// catalog lists every documented operation. Paths are relative to the API
// root (https://auth.mizbancloud.com/api).
var catalog = []endpoint{
`)
	gets := 0
	for _, r := range rows {
		if r.method == "GET" {
			gets++
		}
		fmt.Fprintf(&b, "{Product: %q, Method: %q, Path: %q, Summary: %s", r.product, r.method, r.path, goString(r.summary))
		if len(r.query) > 0 {
			var qs []string
			for _, q := range r.query {
				qs = append(qs, fmt.Sprintf("{%q, %s}", q[0], q[1]))
			}
			fmt.Fprintf(&b, ", Query: []queryParam{%s}", strings.Join(qs, ", "))
		}
		if r.text {
			b.WriteString(", Text: true")
		}
		if r.binary {
			b.WriteString(", Binary: true")
		}
		b.WriteString("},\n")
	}
	b.WriteString("}\n")

	src2, err := format.Source(b.Bytes())
	if err != nil {
		log.Fatalf("formatting: %v", err)
	}
	if err := os.WriteFile(*out, src2, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "%d operations, %d GET -> %s\n", len(rows), gets, *out)
}

// goString quotes s keeping non-ASCII text readable.
func goString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSpace(b.String())
}

func methodIndex(m string) int {
	for i, v := range methods {
		if strings.EqualFold(v, m) {
			return i
		}
	}
	return len(methods)
}

func load(src, file string) map[string]any {
	var data []byte
	var err error
	if strings.HasPrefix(src, "https://") {
		c := &http.Client{Timeout: 60 * time.Second}
		var resp *http.Response
		resp, err = c.Get(strings.TrimRight(src, "/") + "/" + file)
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				log.Fatalf("%s: HTTP %d", file, resp.StatusCode)
			}
			data, err = io.ReadAll(resp.Body)
		}
	} else {
		data, err = os.ReadFile(filepath.Join(src, file))
	}
	if err != nil {
		log.Fatalf("%s: %v", file, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		log.Fatalf("%s: %v", file, err)
	}
	return doc
}
