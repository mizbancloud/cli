package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Path prefixes below the API root, from the "servers" of each OpenAPI spec.
const (
	cdnPrefix     = "/v1/cdn/ng"
	cloudPrefix   = "/v1/cloud"
	storagePrefix = "/v1/object-storage"
	livePrefix    = "/v1/live/service"
)

// toolDef is a tool ready to be added to a server.
type toolDef struct {
	Name     string
	ReadOnly bool
	// Endpoints are the documented operations the tool calls, as
	// "METHOD /template". Empty for api_get and list_api_paths.
	Endpoints []string
	add       func(*sdk.Server)
}

// toolset holds what the tool handlers share.
type toolset struct {
	api   *apiClient
	scrub scrubber
}

// reply is the answer of one API call, rendered by toolset.result.
type reply struct {
	res   *apiResult
	live  bool // Live API: its "key" fields are secrets
	write bool // the call changed something: include the API message
}

func (ts *toolset) call(ctx context.Context, method, path string, query url.Values, body any) (any, error) {
	res, err := ts.api.do(ctx, method, path, query, body)
	if err != nil {
		return nil, err
	}
	return reply{res: res, live: strings.HasPrefix(path, livePrefix+"/"), write: method != http.MethodGet}, nil
}

func (ts *toolset) result(v any, err error) *sdk.CallToolResult {
	if err != nil {
		return errorResult(ts.scrub.scrub(err.Error()))
	}
	var text string
	switch x := v.(type) {
	case reply:
		text, err = formatData(x.res, x.live)
		if err == nil && x.write && x.res.Data != nil {
			text, err = marshalCompact(struct {
				Message string          `json:"message,omitempty"`
				Data    json.RawMessage `json:"data,omitempty"`
			}{x.res.Message, json.RawMessage(text)})
		}
	case string:
		text = x
	default:
		text, err = marshalCompact(x)
	}
	if err != nil {
		return errorResult(ts.scrub.scrub(err.Error()))
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: capOutput(ts.scrub.scrub(text))}}}
}

func errorResult(msg string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: msg}}}
}

func marshalCompact(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// define builds a toolDef from a typed handler. The SDK validates the
// arguments against t.InputSchema before the handler runs.
func define[In any](ts *toolset, endpoints []string, t *sdk.Tool, h func(context.Context, In) (any, error)) toolDef {
	t.Title = t.Annotations.Title
	return toolDef{
		Name: t.Name, ReadOnly: t.Annotations.ReadOnlyHint, Endpoints: endpoints,
		add: func(s *sdk.Server) {
			sdk.AddTool(s, t, func(ctx context.Context, _ *sdk.CallToolRequest, in In) (*sdk.CallToolResult, any, error) {
				v, err := h(ctx, in)
				return ts.result(v, err), nil, nil
			})
		},
	}
}

// confirmRequired is returned by destructive tools called without confirm.
func confirmRequired(action string) error {
	return fmt.Errorf("refused: %s is destructive and needs the user's explicit approval. Nothing was changed. "+
		"Describe exactly what will happen to the user, ask them to approve it, and only after they say yes call this tool again with confirm: true", action)
}

// ---------------------------------------------------------------- schemas

func ptr[T any](v T) *T { return &v }

// ep names one documented operation, e.g. "GET /v1/cloud/servers".
func ep(method, template string) []string { return []string{method + " " + template} }

// object is a strict object schema; properties are listed in the given order.
func object(required []string, props ...namedSchema) *jsonschema.Schema {
	s := &jsonschema.Schema{
		Type:                 "object",
		Properties:           map[string]*jsonschema.Schema{},
		Required:             required,
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
	}
	for _, p := range props {
		s.Properties[p.name] = p.schema
		s.PropertyOrder = append(s.PropertyOrder, p.name)
	}
	return s
}

type namedSchema struct {
	name   string
	schema *jsonschema.Schema
}

func prop(name string, s *jsonschema.Schema) namedSchema { return namedSchema{name, s} }

func idProp(desc string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "integer", Minimum: ptr(1.0), Description: desc}
}

func intRange(desc string, min, max float64) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "integer", Minimum: &min, Maximum: &max, Description: desc}
}

func str(desc string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", Description: desc}
}

func nonEmpty(desc string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", MinLength: ptr(1), Description: desc}
}

func boolean(desc string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "boolean", Description: desc}
}

func enum(desc string, values ...string) *jsonschema.Schema {
	s := &jsonschema.Schema{Type: "string", Description: desc}
	for _, v := range values {
		s.Enum = append(s.Enum, v)
	}
	return s
}

var confirmSchema = boolean("Safety switch. Must be true, and set it only after the user has explicitly approved this exact action in the conversation.")

func domainIDProp() namedSchema {
	return prop("domain_id", idProp("Numeric id of the CDN domain (the `id` field from list_domains)."))
}

func serverIDProp() namedSchema {
	return prop("server_id", idProp("Numeric id of the cloud server (the `id` field from list_servers)."))
}

func datacenterIDProp() namedSchema {
	return prop("datacenter_id", idProp("Object Storage datacenter id. Find the account's datacenters with api_get path /v1/object-storage/activated-datacenters."))
}

// ------------------------------------------------------------ annotations

func readAnn(title string) *sdk.ToolAnnotations {
	// openWorldHint is false for every tool: they only touch the caller's
	// own MizbanCloud account, a closed set of resources.
	return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)}
}

func writeAnn(title string, destructive, idempotent bool) *sdk.ToolAnnotations {
	return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: false, IdempotentHint: idempotent, DestructiveHint: ptr(destructive), OpenWorldHint: ptr(false)}
}

// ------------------------------------------------------------------ tools

type noArgs struct{}

type domainArgs struct {
	DomainID int64 `json:"domain_id"`
}

type serverArgs struct {
	ServerID int64 `json:"server_id"`
}

type datacenterArgs struct {
	DatacenterID int64 `json:"datacenter_id"`
}

func (ts *toolset) definitions() []toolDef {
	var defs []toolDef

	// getNoArgs and getDomain define read tools for a plain GET.
	getNoArgs := func(name, title, path, desc string) {
		defs = append(defs, define(ts, ep(http.MethodGet, path), &sdk.Tool{
			Name: name, Description: desc, Annotations: readAnn(title), InputSchema: object(nil),
		}, func(ctx context.Context, _ noArgs) (any, error) {
			return ts.call(ctx, http.MethodGet, path, nil, nil)
		}))
	}
	getDomain := func(name, title, suffix, desc string) {
		template := cdnPrefix + "/domains/{domain_id}" + suffix
		defs = append(defs, define(ts, ep(http.MethodGet, template), &sdk.Tool{
			Name: name, Description: desc, Annotations: readAnn(title),
			InputSchema: object([]string{"domain_id"}, domainIDProp()),
		}, func(ctx context.Context, a domainArgs) (any, error) {
			return ts.call(ctx, http.MethodGet, fmt.Sprintf("%s/domains/%d%s", cdnPrefix, a.DomainID, suffix), nil, nil)
		}))
	}

	// ---- CDN / DNS
	getNoArgs("list_domains", "List CDN domains", cdnPrefix+"/domains",
		"List the domains (DNS zones) on MizbanCloud CDN with their id, name, status (active / pending), plan, name servers and feature flags. "+
			"Call it first to find the domain_id that every other CDN/DNS tool needs.")
	getDomain("get_domain", "Get CDN domain", "",
		"Get one CDN domain by id: status, plan and limits, assigned name servers, DNSSEC and redirect settings. "+
			"Use it to check whether a domain is active or still waiting for its NS records.")
	getDomain("list_dns_records", "List DNS records", "/dns",
		"List all DNS records of a domain. Each record has id, type, name, content (the value), ttl, proxy (ACTIVE = served through the CDN), protocol and port. "+
			"Use it before updating or deleting a record to get its record_id and current values.")
	defs = append(defs, ts.dnsWriteTool(false), ts.dnsWriteTool(true), ts.deleteDNSTool(), ts.purgeTool())
	getDomain("get_cache_settings", "Get cache settings", "/cache",
		"Get the CDN cache settings of a domain: cache mode and TTL, browser cache, cookie caching, developer mode, always-online, minification and image optimisation flags.")
	getDomain("get_ssl_settings", "Get HTTPS/SSL settings", "/https/ssl/get-configs",
		"Get the HTTPS configuration of a domain: whether edge SSL is on and which certificate is attached, backend protocol, HSTS, TLS versions, HTTP-to-HTTPS redirect and HTTP/3. "+
			"For the list of certificates use api_get path /v1/cdn/ng/domains/{domain_id}/https/ssl.")
	defs = append(defs, ts.trafficReportTool())

	// ---- Cloud servers
	getNoArgs("list_servers", "List cloud servers", cloudPrefix+"/servers",
		"List the cloud servers (VPS) of the account with id, name, status (ON, OFF, BUILD, ...), CPU, RAM, datacenter, IP addresses and disks. "+
			"Call it first to find the server_id that the other cloud tools need.")
	defs = append(defs, define(ts, ep(http.MethodGet, cloudPrefix+"/servers/{server_id}"), &sdk.Tool{
		Name: "get_server", Annotations: readAnn("Get cloud server"),
		Description: "Get the details of one cloud server: status, resources, operating system, networks and IPs, disks, firewall and backup state. " +
			"Use it to check a server's state, e.g. after a power action.",
		InputSchema: object([]string{"server_id"}, serverIDProp()),
	}, func(ctx context.Context, a serverArgs) (any, error) {
		return ts.call(ctx, http.MethodGet, fmt.Sprintf("%s/servers/%d", cloudPrefix, a.ServerID), nil, nil)
	}))
	defs = append(defs, ts.powerTool())
	getNoArgs("list_snapshots", "List snapshots", cloudPrefix+"/snapshots",
		"List the snapshots of the account's cloud servers with id, name, size, disk type, the server they belong to and creation time.")
	defs = append(defs, ts.snapshotTool())
	defs = append(defs, define(ts, ep(http.MethodGet, cloudPrefix+"/volumes"), &sdk.Tool{
		Name: "list_volumes", Annotations: readAnn("List volumes"), InputSchema: object(nil),
		Description: "List the block-storage volumes (disks) of the account: id, name, type (SSD, SAS, NVME), size in GB, status and the server they are attached to.",
	}, func(ctx context.Context, _ noArgs) (any, error) {
		res, err := ts.call(ctx, http.MethodGet, cloudPrefix+"/volumes", nil, nil)
		// The API answers 422 "No disks found" for an account without disks: that is an empty list.
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(apiErr.Message), "no disks found") {
			return []any{}, nil
		}
		return res, err
	}))
	getNoArgs("list_ssh_keys", "List SSH keys", cloudPrefix+"/ssh",
		"List the SSH public keys saved in the account (id, name, public key), which can be installed on new servers.")
	getNoArgs("list_firewalls", "List cloud firewalls", cloudPrefix+"/firewall",
		"List the cloud firewall groups (security groups) of the account with their rules (direction, protocol, ports, remote IPs) and attached servers.")

	// ---- Object storage
	defs = append(defs, define(ts, ep(http.MethodGet, storagePrefix+"/buckets"), &sdk.Tool{
		Name: "list_buckets", Annotations: readAnn("List storage buckets"),
		Description: "List the Object Storage (S3) buckets of the account in one datacenter, with id, name, hostname, cached size and object count, status and settings.",
		InputSchema: object([]string{"datacenter_id"}, datacenterIDProp()),
	}, func(ctx context.Context, a datacenterArgs) (any, error) {
		return ts.call(ctx, http.MethodGet, storagePrefix+"/buckets", url.Values{"datacenter_id": {fmt.Sprint(a.DatacenterID)}}, nil)
	}))
	defs = append(defs, define(ts, ep(http.MethodGet, storagePrefix+"/info"), &sdk.Tool{
		Name: "get_storage_usage", Annotations: readAnn("Get storage usage"),
		Description: "Get the Object Storage account of one datacenter: status, plan, quota, number of buckets, total stored size and object count, and the S3 endpoint. " +
			"Rely on total_size_bytes / total_objects for usage (the live usage block may be empty).",
		InputSchema: object([]string{"datacenter_id"}, datacenterIDProp()),
	}, func(ctx context.Context, a datacenterArgs) (any, error) {
		return ts.call(ctx, http.MethodGet, storagePrefix+"/info", url.Values{"datacenter_id": {fmt.Sprint(a.DatacenterID)}}, nil)
	}))

	// ---- Live / VOD
	getNoArgs("list_channels", "List video channels", livePrefix+"/channels",
		"List the Live/VOD channels (folders of videos: live recordings, uploads and URL imports) with their settings and a summary of each library (video count, duration, size). "+
			"Call it to find the channel_id for list_videos.")
	defs = append(defs, define(ts, ep(http.MethodGet, livePrefix+"/channel/{channel_id}/archives"), &sdk.Tool{
		Name: "list_videos", Annotations: readAnn("List channel videos"),
		Description: "List the videos of one Live/VOD channel, newest first: source (live recording, upload or URL import), title, duration, playback (HLS/DASH/MP4) and embed URLs, " +
			"and whether a video is still being checked or is suspended. For upload/import progress use api_get path /v1/live/service/vod/uploads.",
		InputSchema: object([]string{"channel_id"}, prop("channel_id", idProp("Numeric id of the channel (the `id` field from list_channels)."))),
	}, func(ctx context.Context, a struct {
		ChannelID int64 `json:"channel_id"`
	}) (any, error) {
		return ts.call(ctx, http.MethodGet, fmt.Sprintf("%s/channel/%d/archives", livePrefix, a.ChannelID), nil, nil)
	}))

	// ---- Generic read access
	defs = append(defs, ts.apiGetTool(), ts.listPathsTool())
	return defs
}

// ------------------------------------------------------------------- DNS

type dnsArgs struct {
	DomainID    int64   `json:"domain_id"`
	RecordID    int64   `json:"record_id"`
	Type        string  `json:"type"`
	Name        string  `json:"name"`
	TTL         int     `json:"ttl"`
	Destination *string `json:"destination"`
	Content     *string `json:"content"`
	Proxy       *bool   `json:"proxy"`
	Protocol    *string `json:"protocol"`
	Port        *int    `json:"port"`
	Priority    *int    `json:"priority"`
	Weight      *int    `json:"weight"`
	Service     *string `json:"service"`
	ServiceName *string `json:"service_name"`
}

// dnsFields lists, per record type, the optional fields the API documents
// besides type, name and ttl.
var dnsFields = map[string][]string{
	"A":     {"destination", "proxy", "protocol", "port"},
	"CNAME": {"destination", "proxy", "protocol", "port"},
	"AAAA":  {"destination"},
	"MX":    {"destination", "priority"},
	"TXT":   {"content"},
	"PTR":   {"destination"},
	"NS":    {"destination"},
	"SRV":   {"destination", "protocol", "proxy", "port", "priority", "weight", "service", "service_name"},
}

func dnsBody(a dnsArgs, update bool) (map[string]any, error) {
	given := map[string]any{}
	set := func(k string, ok bool, v any) {
		if ok {
			given[k] = v
		}
	}
	set("destination", a.Destination != nil, deref(a.Destination))
	set("content", a.Content != nil, deref(a.Content))
	set("proxy", a.Proxy != nil, deref(a.Proxy))
	set("protocol", a.Protocol != nil, deref(a.Protocol))
	set("port", a.Port != nil, deref(a.Port))
	set("priority", a.Priority != nil, deref(a.Priority))
	set("weight", a.Weight != nil, deref(a.Weight))
	set("service", a.Service != nil, deref(a.Service))
	set("service_name", a.ServiceName != nil, deref(a.ServiceName))

	allowed := map[string]bool{}
	for _, f := range dnsFields[a.Type] {
		allowed[f] = true
	}
	for k := range given {
		if !allowed[k] {
			return nil, fmt.Errorf("%s records do not take %q (allowed: %s)", a.Type, k, strings.Join(dnsFields[a.Type], ", "))
		}
	}
	if strings.TrimSpace(a.Name) == "" {
		return nil, fmt.Errorf("name is required (use @ for the domain itself)")
	}
	if a.Type == "TXT" {
		if strings.TrimSpace(deref(a.Content)) == "" {
			return nil, fmt.Errorf("TXT records need content (the text value); they do not use destination")
		}
	} else if strings.TrimSpace(deref(a.Destination)) == "" {
		return nil, fmt.Errorf("%s records need destination (the value of the record)", a.Type)
	}
	if p, ok := given["protocol"].(string); ok {
		want := []string{"DEFAULT", "HTTPS", "HTTP"}
		if a.Type == "SRV" {
			want = []string{"TCP", "UDP", "TLS"}
		}
		if !contains(want, p) {
			return nil, fmt.Errorf("protocol for %s records must be one of %s", a.Type, strings.Join(want, ", "))
		}
	}
	// Leaving proxy out of an update of an A/CNAME record would turn the CDN
	// proxy off. Make the agent say what it wants.
	if update && (a.Type == "A" || a.Type == "CNAME") && a.Proxy == nil {
		return nil, fmt.Errorf("proxy is required when updating %s records: pass the current value from list_dns_records (proxy ACTIVE = true) unless the user asked to change it", a.Type)
	}
	body := map[string]any{"type": a.Type, "name": a.Name, "ttl": a.TTL}
	for k, v := range given {
		body[k] = v
	}
	return body, nil
}

func (ts *toolset) dnsWriteTool(update bool) toolDef {
	required := []string{"domain_id", "type", "name", "ttl"}
	props := []namedSchema{domainIDProp()}
	name, title, method, template := "create_dns_record", "Create DNS record", http.MethodPost, cdnPrefix+"/domains/{domain_id}/dns"
	desc := "Create a DNS record in a domain's zone on MizbanCloud. This changes live DNS: confirm the record with the user first. " +
		"Values: TXT uses `content`; every other type uses `destination` (IPv4 for A, IPv6 for AAAA, a host name for CNAME, MX, NS, PTR and SRV). " +
		"A and CNAME records can be proxied through the CDN (`proxy`: true, `protocol` to the origin, `port`)."
	ann := writeAnn(title, false, false)
	if update {
		required = []string{"domain_id", "record_id", "type", "name", "ttl"}
		props = append(props, prop("record_id", idProp("Numeric id of the DNS record (the `id` field from list_dns_records).")))
		name, title, method, template = "update_dns_record", "Update DNS record", http.MethodPut, cdnPrefix+"/domains/{domain_id}/dns/{record_id}"
		desc = "Replace a DNS record with new values. This changes live DNS: tell the user what will change first. " +
			"Send the complete record (type, name, ttl, value and, for A/CNAME, proxy), not only the changed field: read the current values with list_dns_records. " +
			"TXT uses `content`; every other type uses `destination`."
		ann = writeAnn(title, true, true)
	}
	props = append(props,
		prop("type", enum("Record type.", "A", "AAAA", "CNAME", "MX", "TXT", "PTR", "SRV", "NS")),
		prop("name", nonEmpty("Record name relative to the domain, e.g. www or mail; @ for the domain itself.")),
		prop("ttl", intRange("Time to live in seconds (0-65535), e.g. 120 or 3600.", 0, 65535)),
		prop("destination", str("Value for every type except TXT: IPv4 (A), IPv6 (AAAA) or a host name (CNAME, MX, NS, PTR, SRV target).")),
		prop("content", str("Value of a TXT record (the text). Only for TXT.")),
		prop("proxy", boolean("A, CNAME, SRV: serve this host through the MizbanCloud CDN (true) or answer with the plain DNS value (false).")),
		prop("protocol", enum("A/CNAME: protocol from the CDN to the origin (DEFAULT uses the domain's backend-protocol setting, HTTP or HTTPS). SRV: TCP, UDP or TLS.",
			"DEFAULT", "HTTP", "HTTPS", "TCP", "UDP", "TLS")),
		prop("port", intRange("A/CNAME: origin port when proxied. SRV: service port.", 1, 65535)),
		prop("priority", intRange("MX and SRV priority (lower is preferred).", 0, 65535)),
		prop("weight", intRange("SRV weight.", 0, 65535)),
		prop("service", str("SRV: service label, e.g. sip.")),
		prop("service_name", str("SRV: service name, e.g. voip.")),
	)
	return define(ts, ep(method, template), &sdk.Tool{
		Name: name, Description: desc, Annotations: ann, InputSchema: object(required, props...),
	}, func(ctx context.Context, a dnsArgs) (any, error) {
		body, err := dnsBody(a, update)
		if err != nil {
			return nil, err
		}
		path := fmt.Sprintf("%s/domains/%d/dns", cdnPrefix, a.DomainID)
		if update {
			path += fmt.Sprintf("/%d", a.RecordID)
		}
		return ts.call(ctx, method, path, nil, body)
	})
}

func (ts *toolset) deleteDNSTool() toolDef {
	return define(ts, ep(http.MethodDelete, cdnPrefix+"/domains/{domain_id}/dns/{record_id}"), &sdk.Tool{
		Name: "delete_dns_record", Annotations: writeAnn("Delete DNS record", true, true),
		Description: "Delete one DNS record from a domain's zone. DESTRUCTIVE: the host stops resolving at once. " +
			"Before calling, show the user the record (type, name, value from list_dns_records) and ask them to confirm; then call with confirm: true.",
		// confirm is not schema-required: without it the handler explains what to do.
		InputSchema: object([]string{"domain_id", "record_id"},
			domainIDProp(),
			prop("record_id", idProp("Numeric id of the DNS record (the `id` field from list_dns_records).")),
			prop("confirm", confirmSchema)),
	}, func(ctx context.Context, a struct {
		DomainID int64 `json:"domain_id"`
		RecordID int64 `json:"record_id"`
		Confirm  bool  `json:"confirm"`
	}) (any, error) {
		if !a.Confirm {
			return nil, confirmRequired(fmt.Sprintf("deleting DNS record %d of domain %d", a.RecordID, a.DomainID))
		}
		return ts.call(ctx, http.MethodDelete, fmt.Sprintf("%s/domains/%d/dns/%d", cdnPrefix, a.DomainID, a.RecordID), nil, nil)
	})
}

// ------------------------------------------------------------------ cache

func (ts *toolset) purgeTool() toolDef {
	return define(ts, ep(http.MethodPost, cdnPrefix+"/domains/{domain_id}/cache/edge/purge-cache"), &sdk.Tool{
		Name: "purge_cache", Annotations: writeAnn("Purge CDN cache", true, true),
		Description: "Remove cached copies from the CDN edge servers so the next requests fetch fresh content from the origin. " +
			"Normally pass `paths` with the specific URLs to purge. Purging the whole cache of the domain and all its sub domains (`purge_everything`: true) " +
			"is DESTRUCTIVE (every request hits the origin until the cache warms up again): ask the user first and also pass confirm: true. The purge is applied a few seconds after the call.",
		InputSchema: object([]string{"domain_id"},
			domainIDProp(),
			prop("paths", &jsonschema.Schema{
				Type: "array", MinItems: ptr(1), MaxItems: ptr(500),
				Items:       nonEmpty("A path starting with / (purged on every proxied host of the domain, e.g. /assets/app.css or /images/*) or host/path for one sub domain (e.g. blog.example.com/index.html). A query string is ignored: all variants are purged."),
				Description: "URLs to purge. Give this, or purge_everything, not both.",
			}),
			prop("purge_everything", boolean("Purge the entire cache of the domain and all its sub domains. Needs confirm: true.")),
			prop("confirm", confirmSchema)),
	}, func(ctx context.Context, a struct {
		DomainID        int64    `json:"domain_id"`
		Paths           []string `json:"paths"`
		PurgeEverything bool     `json:"purge_everything"`
		Confirm         bool     `json:"confirm"`
	}) (any, error) {
		path := fmt.Sprintf("%s/domains/%d/cache/edge/purge-cache", cdnPrefix, a.DomainID)
		switch {
		case a.PurgeEverything && len(a.Paths) > 0:
			return nil, fmt.Errorf("give either paths or purge_everything, not both")
		case a.PurgeEverything:
			if !a.Confirm {
				return nil, confirmRequired(fmt.Sprintf("purging the entire CDN cache of domain %d", a.DomainID))
			}
			// The API purges everything when paths is absent.
			return ts.call(ctx, http.MethodPost, path, nil, map[string]any{})
		case len(a.Paths) == 0:
			// An empty list would purge everything: never send one by accident.
			return nil, fmt.Errorf("give the paths to purge, or set purge_everything: true (with confirm: true) to purge the whole cache")
		}
		for _, p := range a.Paths {
			if strings.TrimSpace(p) == "" {
				return nil, fmt.Errorf("paths must not contain empty entries")
			}
		}
		return ts.call(ctx, http.MethodPost, path, nil, map[string]any{"paths": a.Paths})
	})
}

// ---------------------------------------------------------------- reports

func (ts *toolset) trafficReportTool() toolDef {
	return define(ts, ep(http.MethodPost, cdnPrefix+"/domains/{domain_id}/reports"), &sdk.Tool{
		Name: "get_domain_traffic_report", Annotations: readAnn("Get CDN traffic report"),
		Description: "Get an analytics report of a CDN domain from its edge logs (read-only, even though the API uses POST): traffic, requests, unique visitors, " +
			"status codes, response time over time, top countries, top client IPs, 5xx errors or WAF events. Some reports, a custom `end`, a `start` older than 31 days " +
			"and the `domain` filter need a plan that includes them; the API answers with an error otherwise. `start` may not be older than 90 days.",
		InputSchema: object([]string{"domain_id", "report", "start"},
			domainIDProp(),
			prop("report", enum("Report to return: ts_* are time series (traffic in bytes, request count, unique users, status codes, request time); most_* are top lists; errors_5xx_detail and waf_detail are event lists.",
				"ts_traffic_count", "ts_request_count", "ts_user_count", "ts_status_codes", "ts_request_time",
				"most_request_country", "most_hightraffic_country", "most_request_per_ip", "errors_5xx_detail", "waf_detail")),
			prop("start", nonEmpty("Start of the range as YYYY-MM-DD HH:MM:SS in `timezone`, e.g. 2026-12-01 00:00:00.")),
			prop("end", str("End of the range, same format. Default: now. Needs a plan with custom date ranges.")),
			prop("timezone", str("IANA timezone of start/end and of the answer. Default: Asia/Tehran.")),
			prop("domain", str("Only this host (the domain itself or one of its sub domains), e.g. blog.example.com. Needs a supporting plan.")),
			prop("search", str("Filter term for the list reports (e.g. an IP for waf_detail).")),
			prop("page", idProp("Page number for long list reports.")),
			prop("count", idProp("Rows per page for long list reports."))),
	}, func(ctx context.Context, a struct {
		DomainID int64  `json:"domain_id"`
		Report   string `json:"report"`
		Start    string `json:"start"`
		End      string `json:"end"`
		Timezone string `json:"timezone"`
		Domain   string `json:"domain"`
		Search   string `json:"search"`
		Page     int64  `json:"page"`
		Count    int64  `json:"count"`
	}) (any, error) {
		body := map[string]any{"report": a.Report, "start": a.Start, "timezone": a.Timezone}
		if a.Timezone == "" {
			body["timezone"] = "Asia/Tehran"
		}
		for k, v := range map[string]string{"end": a.End, "domain": a.Domain, "search": a.Search} {
			if v != "" {
				body[k] = v
			}
		}
		if a.Page > 0 {
			body["page"] = a.Page
		}
		if a.Count > 0 {
			body["count"] = a.Count
		}
		res, err := ts.call(ctx, http.MethodPost, fmt.Sprintf("%s/domains/%d/reports", cdnPrefix, a.DomainID), nil, body)
		if r, ok := res.(reply); ok {
			r.write = false // a query, not a change
			return r, err
		}
		return res, err
	})
}

// ------------------------------------------------------------------ cloud

var powerActions = map[string]string{"start": "on", "stop": "off", "reboot": "reboot", "hard_reboot": "restart"}

func (ts *toolset) powerTool() toolDef {
	var endpoints []string
	for _, op := range []string{"on", "off", "reboot", "restart"} {
		endpoints = append(endpoints, http.MethodPut+" "+cloudPrefix+"/servers/{server_id}/power/"+op)
	}
	return define(ts, endpoints, &sdk.Tool{
		Name: "server_power", Annotations: writeAnn("Cloud server power", true, false),
		Description: "Change the power state of a cloud server: start (power on), stop (power off), reboot (graceful OS reboot) or hard_reboot (power cycle, for a hung server). " +
			"stop, reboot and hard_reboot interrupt the server's services and are DESTRUCTIVE: tell the user which server (name and id) will be affected, get their approval, " +
			"then call with confirm: true. start needs no confirmation. The change is applied shortly after the call: check it with get_server.",
		InputSchema: object([]string{"server_id", "action"},
			serverIDProp(),
			prop("action", enum("start, stop, reboot (soft) or hard_reboot.", "start", "stop", "reboot", "hard_reboot")),
			prop("confirm", confirmSchema)),
	}, func(ctx context.Context, a struct {
		ServerID int64  `json:"server_id"`
		Action   string `json:"action"`
		Confirm  bool   `json:"confirm"`
	}) (any, error) {
		op, ok := powerActions[a.Action]
		if !ok {
			return nil, fmt.Errorf("unknown action %q", a.Action)
		}
		if a.Action != "start" && !a.Confirm {
			return nil, confirmRequired(fmt.Sprintf("%s of server %d", strings.ReplaceAll(a.Action, "_", " "), a.ServerID))
		}
		return ts.call(ctx, http.MethodPut, fmt.Sprintf("%s/servers/%d/power/%s", cloudPrefix, a.ServerID, op), nil, nil)
	})
}

func (ts *toolset) snapshotTool() toolDef {
	return define(ts, ep(http.MethodPost, cloudPrefix+"/snapshots"), &sdk.Tool{
		Name: "create_snapshot", Annotations: writeAnn("Create server snapshot", false, false),
		Description: "Take a snapshot of the current state of a cloud server's disk. It creates a new resource in the account: confirm with the user first. " +
			"The snapshot appears in list_snapshots when it is ready.",
		InputSchema: object([]string{"server_id", "name"},
			serverIDProp(),
			prop("name", nonEmpty("Name for the new snapshot."))),
	}, func(ctx context.Context, a struct {
		ServerID int64  `json:"server_id"`
		Name     string `json:"name"`
	}) (any, error) {
		return ts.call(ctx, http.MethodPost, cloudPrefix+"/snapshots", nil, map[string]any{"server_id": a.ServerID, "name": a.Name})
	})
}

// ---------------------------------------------------------------- generic

func (ts *toolset) apiGetTool() toolDef {
	return define(ts, nil, &sdk.Tool{
		Name: "api_get", Annotations: readAnn("Read any MizbanCloud endpoint"),
		Description: "Perform a read-only GET on any documented MizbanCloud API endpoint not covered by a dedicated tool (WAF, DDoS, firewall rules, page rules, certificates, " +
			"usage, backups, licenses, traffic, Live stream keys and analytics, Object Storage plans, ...). The path must match a documented GET path: call list_api_paths to see them. " +
			"Use the concrete ids in place of the {placeholders}, e.g. /v1/cdn/ng/domains/12/waf. Only documented query parameters are accepted.",
		InputSchema: object([]string{"path"},
			prop("path", nonEmpty("API path relative to https://auth.mizbancloud.com/api, e.g. /v1/cloud/backups or /v1/cdn/ng/domains/12/usage.")),
			prop("query", &jsonschema.Schema{
				Type:        "object",
				Description: "Query parameters, e.g. {\"datacenter_id\": 2}. Values are strings, numbers or booleans.",
				AdditionalProperties: &jsonschema.Schema{
					Types: []string{"string", "number", "boolean"},
				},
			})),
	}, func(ctx context.Context, a struct {
		Path  string         `json:"path"`
		Query map[string]any `json:"query"`
	}) (any, error) {
		_, p, q, err := resolveAPIGet(a.Path, a.Query)
		if err != nil {
			return nil, err
		}
		return ts.call(ctx, http.MethodGet, p, q, nil)
	})
}

func (ts *toolset) listPathsTool() toolDef {
	return define(ts, nil, &sdk.Tool{
		Name: "list_api_paths", Annotations: readAnn("List readable API paths"),
		Description: "List the documented GET endpoints that api_get accepts, with a summary and their query parameters. Works offline (no API call). " +
			"Filter by product to keep the list short.",
		InputSchema: object(nil, prop("product", enum("Only this product: cdn (CDN and DNS), cloud (servers, volumes, networks, backups), storage (Object Storage) or live (Live streaming and VOD).",
			"cdn", "cloud", "storage", "live"))),
	}, func(_ context.Context, a struct {
		Product string `json:"product"`
	}) (any, error) {
		return listAPIGetPaths(a.Product), nil
	})
}

// --------------------------------------------------------------- helpers

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
