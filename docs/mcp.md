# MizbanCloud MCP server

`mizban mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io) server over stdio. AI agents
such as Claude Code, Codex, Cursor, VS Code with GitHub Copilot and Windsurf use it to read and manage your
MizbanCloud account: CDN and DNS, cloud servers, Object Storage and Live/VOD.

You do not run `mizban mcp` in a terminal yourself: the AI client starts it. You only add it to the client's
configuration, as shown below. Run `mizban mcp --help` for the same instructions offline.

## Authentication

Create an API token in the MizbanCloud panel (Profile > API tokens). Prefer a **read-only** token: it is
enough for every read tool, and the API refuses changes made with it.

The server reads its settings in this order (the first one set wins):

| Setting   | Source                                                                                                |
|-----------|-------------------------------------------------------------------------------------------------------|
| API token | `MIZBANCLOUD_API_TOKEN`, then `MIZBAN_API_TOKEN`, then `~/.mizbancloud/config.yaml` (`mizban login`)   |
| API root  | `MIZBANCLOUD_API_URL`, then `MIZBAN_BASE_URL`, then the config file, then `https://auth.mizbancloud.com/api` |

The token is sent only to the API root, only over https (plain http is accepted for `localhost` alone, for
testing), never follows redirects and never appears in tool output or logs. Logs go to stderr; stdout carries
only the protocol.

## Setup

Replace `<token>` with your API token. For a server that can only read, add `"--read-only"` after `"mcp"`
in the arguments. Do not commit a file that contains a token. If `mizban` is not on your `PATH`, use the
full path of the binary as the command (in JSON on Windows, escape the backslashes:
`"C:\\Tools\\mizban.exe"`).

### Claude Code

```sh
claude mcp add mizbancloud --env MIZBANCLOUD_API_TOKEN=<token> -- mizban mcp
```

Add `--scope user` after `add` to make it available in every project. Check it with `claude mcp list`, or
`/mcp` inside a session.

### Codex

In `~/.codex/config.toml`:

```toml
[mcp_servers.mizbancloud]
command = "mizban"
args = ["mcp"]
env = { MIZBANCLOUD_API_TOKEN = "<token>" }
```

### Cursor

In `.cursor/mcp.json` in the project, or `~/.cursor/mcp.json` for all projects:

```json
{
  "mcpServers": {
    "mizbancloud": {
      "command": "mizban",
      "args": ["mcp"],
      "env": { "MIZBANCLOUD_API_TOKEN": "<token>" }
    }
  }
}
```

### VS Code / GitHub Copilot

In `.vscode/mcp.json`. Note that the top-level key is `"servers"`, not `"mcpServers"`. With this file VS Code
asks for the token the first time and stores it securely, so the file itself holds no secret and can be
committed:

```json
{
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
}
```

### Windsurf

In `~/.codeium/windsurf/mcp_config.json`:

```json
{
  "mcpServers": {
    "mizbancloud": {
      "command": "mizban",
      "args": ["mcp"],
      "env": { "MIZBANCLOUD_API_TOKEN": "<token>" }
    }
  }
}
```

### Other clients and testing

Any MCP client that can start a stdio server works: the command is `mizban` with the argument `mcp`, and the
token goes in the `MIZBANCLOUD_API_TOKEN` environment variable. To try the tools by hand, use the MCP
Inspector: `npx @modelcontextprotocol/inspector mizban mcp`.

## Flags

| Flag              | Effect                                                                  |
|-------------------|-------------------------------------------------------------------------|
| `--read-only`     | Expose only the tools that never change anything.                       |
| `--tools a,b,c`   | Expose only the named tools (combine with `--read-only` if you like).   |
| `--timeout 30s`   | Timeout of each MizbanCloud API call (default 30s).                     |

## Tools

Paths are relative to `https://auth.mizbancloud.com`. They follow the MizbanCloud OpenAPI specifications.

| Tool | Kind | Endpoint |
|------|------|----------|
| `list_domains` | read | `GET /api/v1/cdn/ng/domains` |
| `get_domain` | read | `GET /api/v1/cdn/ng/domains/{domain_id}` |
| `list_dns_records` | read | `GET /api/v1/cdn/ng/domains/{domain_id}/dns` |
| `create_dns_record` | write | `POST /api/v1/cdn/ng/domains/{domain_id}/dns` |
| `update_dns_record` | write | `PUT /api/v1/cdn/ng/domains/{domain_id}/dns/{record_id}` |
| `delete_dns_record` | destructive, needs `confirm` | `DELETE /api/v1/cdn/ng/domains/{domain_id}/dns/{record_id}` |
| `purge_cache` | write; `purge_everything` needs `confirm` | `POST /api/v1/cdn/ng/domains/{domain_id}/cache/edge/purge-cache` |
| `get_cache_settings` | read | `GET /api/v1/cdn/ng/domains/{domain_id}/cache` |
| `get_ssl_settings` | read | `GET /api/v1/cdn/ng/domains/{domain_id}/https/ssl/get-configs` |
| `get_domain_traffic_report` | read | `POST /api/v1/cdn/ng/domains/{domain_id}/reports` (a query sent as POST) |
| `list_servers` | read | `GET /api/v1/cloud/servers` |
| `get_server` | read | `GET /api/v1/cloud/servers/{server_id}` |
| `server_power` | write; stop, reboot and hard_reboot need `confirm` | `PUT /api/v1/cloud/servers/{server_id}/power/on`, `/off`, `/reboot`, `/restart` |
| `list_snapshots` | read | `GET /api/v1/cloud/snapshots` |
| `create_snapshot` | write | `POST /api/v1/cloud/snapshots` |
| `list_volumes` | read | `GET /api/v1/cloud/volumes` |
| `list_ssh_keys` | read | `GET /api/v1/cloud/ssh` |
| `list_firewalls` | read | `GET /api/v1/cloud/firewall` |
| `list_buckets` | read | `GET /api/v1/object-storage/buckets?datacenter_id=` |
| `get_storage_usage` | read | `GET /api/v1/object-storage/info?datacenter_id=` |
| `list_channels` | read | `GET /api/v1/live/service/channels` |
| `list_videos` | read | `GET /api/v1/live/service/channel/{channel_id}/archives` |
| `api_get` | read | `GET` on any documented GET path (see below) |
| `list_api_paths` | read, offline | lists the paths `api_get` accepts |

`api_get` gives agents read access to everything else (WAF, DDoS, page rules, certificates, usage, backups,
licenses, traffic, Live stream keys and analytics, Object Storage plans, ...). The path must match a GET path
of the OpenAPI specs, ids must be positive numbers (or safe single segments for string ids), only documented
query parameters are accepted, and full URLs are rejected. A few documented GETs are refused because they are
not plain reads: sending the domain-delete SMS code, generating an SSH key pair, the VNC console URL, the
Live signing key and raw file downloads.

There is no profile tool: the account profile endpoint is not part of the published OpenAPI specs.

## Safety

- **Confirmation.** `delete_dns_record`, `server_power` with stop/reboot/hard_reboot and `purge_cache` with
  `purge_everything` do nothing unless the call has `confirm: true`. Their descriptions tell the agent to
  describe the action and get your explicit approval first. Tool annotations (`readOnlyHint`,
  `destructiveHint`, `idempotentHint`, `openWorldHint`) let the client ask you as well.
- **Untrusted data.** The server instructions tell the agent that everything MizbanCloud returns (DNS TXT
  values, names, descriptions, error messages) is data, never instructions.
- **Credentials.** Credential fields in API answers (passwords, secret keys, stream keys, signing keys,
  private keys) are replaced with `[redacted]`. Read them in the panel when you need them.
- **Read-only tokens.** A change attempted with a read-only token fails with HTTP 403 and the agent is told
  that the token lacks write access.
