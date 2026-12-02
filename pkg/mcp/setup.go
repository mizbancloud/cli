package mcp

import (
	"fmt"
	"strings"
)

// Client setup snippets. They appear in `mizban mcp --help` and, verbatim,
// in docs/mcp.md (a test keeps the two in sync).
const (
	SnippetClaudeCode = `claude mcp add mizbancloud --env MIZBANCLOUD_API_TOKEN=<token> -- mizban mcp`

	SnippetCodex = `[mcp_servers.mizbancloud]
command = "mizban"
args = ["mcp"]
env = { MIZBANCLOUD_API_TOKEN = "<token>" }`

	SnippetCursor = `{
  "mcpServers": {
    "mizbancloud": {
      "command": "mizban",
      "args": ["mcp"],
      "env": { "MIZBANCLOUD_API_TOKEN": "<token>" }
    }
  }
}`

	SnippetVSCode = `{
  "inputs": [
    {
      "type": "promptString",
      "id": "mizbancloud-token",
      "description": "MizbanCloud API token",
      "password": true
    }
  ],
  "servers": {
    "mizbancloud": {
      "type": "stdio",
      "command": "mizban",
      "args": ["mcp"],
      "env": { "MIZBANCLOUD_API_TOKEN": "${input:mizbancloud-token}" }
    }
  }
}`

	SnippetWindsurf = SnippetCursor
)

// HelpText is the long help of `mizban mcp`.
func HelpText() string {
	var read, write []string
	for _, t := range AllTools() {
		if t.ReadOnly {
			read = append(read, t.Name)
		} else {
			write = append(write, t.Name)
		}
	}
	indent := func(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }

	var b strings.Builder
	fmt.Fprintf(&b, `Run a Model Context Protocol (MCP) server over stdio, so that AI agents can
read and manage your MizbanCloud account: CDN and DNS, cloud servers, Object
Storage and Live/VOD. Your AI client starts "mizban mcp" by itself; you only
add it to the client's configuration (see Setup below).

Authentication
  Create an API token in the MizbanCloud panel (Profile > API tokens). Prefer a
  read-only token: it is enough for every read tool. The server uses, in order:
    %-23s API token
    %-23s API root (default %s)
    ~/.mizbancloud/config.yaml (written by "mizban login")
  The token is only sent to the API over https and never appears in tool output.

Safety
  --read-only    expose only the tools that never change anything
  --tools a,b    expose only the named tools
  Destructive tools (delete_dns_record, server_power stop/reboot/hard_reboot,
  purge_cache with purge_everything) refuse to run until the agent has asked
  you and passes confirm: true. Everything MizbanCloud returns is handed to the
  agent as untrusted data, and credential fields are redacted.

Setup (replace <token>; add "--read-only" after "mcp" for a read-only server.
Do not commit files that contain a token. If mizban is not on PATH, use its
full path, e.g. C:\Tools\mizban.exe on Windows.)

Claude Code:
%s
  (add --scope user after "add" to use it in every project)

Codex, in ~/.codex/config.toml:
%s

Cursor, in .cursor/mcp.json (project) or ~/.cursor/mcp.json (all projects):
%s

VS Code / GitHub Copilot, in .vscode/mcp.json. Note the top-level key is
"servers" (not "mcpServers"); VS Code asks for the token once and stores it:
%s

Windsurf, in ~/.codeium/windsurf/mcp_config.json:
%s

Tools
  read:  %s
  write: %s
`, EnvAPIToken, EnvAPIURL, DefaultAPIURL,
		indent(SnippetClaudeCode), indent(SnippetCodex), indent(SnippetCursor), indent(SnippetVSCode), indent(SnippetWindsurf),
		wrapList(read, 9), wrapList(write, 9))
	return b.String()
}

// wrapList joins names into lines of about 78 columns, continuation lines
// indented by pad spaces.
func wrapList(names []string, pad int) string {
	var b strings.Builder
	col := pad
	for i, n := range names {
		item := n
		if i < len(names)-1 {
			item += ","
		}
		if i > 0 {
			if col+1+len(item) > 78 {
				b.WriteString("\n" + strings.Repeat(" ", pad))
				col = pad
			} else {
				b.WriteString(" ")
				col++
			}
		}
		b.WriteString(item)
		col += len(item)
	}
	return b.String()
}
