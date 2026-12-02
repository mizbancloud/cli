# MizbanCloud CLI

[![Go Version](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat&logo=go)](https://go.dev/)
[![License](https://img.shields.io/badge/License-GPL--2.0-blue.svg)](LICENSE.txt)
[![Platform](https://img.shields.io/badge/Platform-Linux%20%7C%20macOS%20%7C%20Windows-lightgrey)](https://github.com/mizbancloud/cli/releases)

`mizban` is the command-line interface for MizbanCloud: cloud servers (IaaS), CDN and support tickets.
It is built for people at a terminal and for scripts, CI pipelines and AI coding agents:

- machine-readable output with `--output json`,
- credentials from the environment (`MIZBANCLOUD_API_TOKEN`),
- one confirmation rule for destructive actions (`--yes`),
- meaningful exit codes and API error details.

## Table of Contents

- [Installation](#installation)
- [Quick Start](#quick-start)
- [Authentication](#authentication)
- [Configuration](#configuration)
- [Output Formats](#output-formats)
- [Destructive Actions and `--yes`](#destructive-actions-and---yes)
- [Exit Codes](#exit-codes)
- [Use with AI agents (MCP)](#use-with-ai-agents-mcp)
- [Command Reference](#command-reference)
- [Development](#development)
- [Security](#security)
- [License](#license)

## Installation

Release binaries are published on [GitHub Releases](https://github.com/mizbancloud/cli/releases) for
Linux, macOS and Windows on amd64 and arm64, together with a `SHA256SUMS` file.

### Install script (Linux and macOS)

```bash
curl -fsSL https://raw.githubusercontent.com/mizbancloud/cli/main/install.sh | sh
```

The script detects your OS and CPU architecture, downloads the matching binary from the latest release,
verifies it against `SHA256SUMS` (it stops with an error on a mismatch) and installs it as `mizban` into
`/usr/local/bin` when run as root, otherwise into `~/.local/bin`. It finishes by printing `mizban --version`.

Options (environment variables): `MIZBAN_VERSION=v1.2.0` installs a specific release,
`MIZBAN_INSTALL_DIR=/opt/bin` changes the target directory.

### Install script (Windows PowerShell)

```powershell
irm https://raw.githubusercontent.com/mizbancloud/cli/main/install.ps1 | iex
```

Installs `mizban.exe` into `%LOCALAPPDATA%\mizban\bin`, adds that directory to your user `PATH` and verifies
the download against `SHA256SUMS`. Open a new terminal afterwards. The same `MIZBAN_VERSION` and
`MIZBAN_INSTALL_DIR` variables are supported; `MIZBAN_NO_MODIFY_PATH=1` leaves `PATH` unchanged.

### Manual download

Pick the file for your platform:

| Platform              | File                       |
|-----------------------|----------------------------|
| Linux x86-64          | `mizban-linux-amd64`       |
| Linux ARM64           | `mizban-linux-arm64`       |
| macOS Intel           | `mizban-darwin-amd64`      |
| macOS Apple Silicon   | `mizban-darwin-arm64`      |
| Windows x86-64        | `mizban-windows-amd64.exe` |
| Windows ARM64         | `mizban-windows-arm64.exe` |

```bash
curl -fLO https://github.com/mizbancloud/cli/releases/latest/download/mizban-linux-amd64
curl -fLO https://github.com/mizbancloud/cli/releases/latest/download/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS      # macOS: shasum -a 256 -c --ignore-missing SHA256SUMS
chmod +x mizban-linux-amd64
sudo mv mizban-linux-amd64 /usr/local/bin/mizban
mizban --version
```

### Build from source

Requires Go 1.27.4 or later (`go.mod` pins `toolchain go1.27.4`).

```bash
git clone https://github.com/mizbancloud/cli.git
cd cli
make build          # bin/mizban, with version, commit and build date
make cross          # all release targets in bin/
```

Or install with the Go toolchain: `go install github.com/mizbancloud/cli/cmd/mizban@latest`.

## Quick Start

```bash
# 1. Authenticate (create an API token in the MizbanCloud panel first)
export MIZBANCLOUD_API_TOKEN=...        # or: mizban login

# 2. List your cloud servers
mizban server list

# 3. List your CDN domains as JSON
mizban domain list -o json

# 4. Check who you are
mizban profile show
```

## Authentication

The CLI authenticates every request with an **API token** sent as `Authorization: Bearer <token>`.
Create tokens in the [MizbanCloud panel](https://panel.mizbancloud.com). Tokens can be **read-only**:
the API refuses any change made with them (`HTTP 403`, exit code 3).

**For automation and AI agents, use a read-only token** unless the job really has to change resources,
and pass it through the environment rather than the command line.

There are two ways to provide the token:

```bash
# 1. Environment variable (recommended for scripts, CI and agents; nothing is written to disk)
export MIZBANCLOUD_API_TOKEN=...

# 2. Save it in the config file
mizban login                                   # prompts for the token (input hidden)
echo "$TOKEN" | mizban login --token-stdin     # reads it from stdin
mizban login --token "$TOKEN"                  # works, but the token lands in shell history

mizban logout                                  # removes the saved token
```

`mizban login` verifies the token against the API before saving it. The CLI never prints the token,
neither in normal output nor in error messages.

Precedence, highest first:

| Setting      | 1st                      | 2nd                                       | 3rd                                  |
|--------------|--------------------------|-------------------------------------------|--------------------------------------|
| API token    | `MIZBANCLOUD_API_TOKEN`  | `token` saved by `mizban login`           | (none: commands fail with exit code 3) |
| API base URL | `MIZBANCLOUD_API_URL`    | `base_url` in the config file             | `https://auth.mizbancloud.com/api`   |

`mizban login --url <url>` verifies the token against `<url>` and saves it as `base_url`.

## Configuration

The config file is `~/.mizbancloud/config.yaml` (`%USERPROFILE%\.mizbancloud\config.yaml` on Windows),
created with owner-only permissions:

```yaml
token: your-api-token
base_url: https://auth.mizbancloud.com/api
```

### Environment variables

| Variable                | Description                                                   |
|-------------------------|---------------------------------------------------------------|
| `MIZBANCLOUD_API_TOKEN` | API token; overrides the saved token                          |
| `MIZBANCLOUD_API_URL`   | API base URL; overrides `base_url` from the config file       |
| `MIZBANCLOUD_CONFIG`    | Path of an alternative config file                            |

Environment values are never written to the config file.

## Output Formats

Every command accepts the global flag `--output`/`-o`:

- `table` (default): human-readable text.
- `json`: exactly one JSON document on **stdout** and nothing else.

```bash
mizban server list -o json
mizban domain get 123 -o json | jq '.name'
mizban dns list --domain 1 -o json | jq '.[] | select(.type == "A")'
```

In JSON mode:

- **list, get, show and status commands** print the `data` returned by the API unchanged
  (an array or an object; an empty list is `[]`).
- **commands that change something** print
  `{"success": true, "message": "...", "data": ...}` where `data` is the API response data, if any.
- **errors** are printed to **stderr** as
  `{"error": {"message": "...", "exit_code": 1, "status": 422, "api_message": "...", "errors": {"field": ["..."]}}}`;
  stdout stays empty.

Prompts, warnings and errors always go to stderr in every mode, so stdout can be piped safely.
`--json` is accepted as a shorthand for `--output json`.

## Destructive Actions and `--yes`

Commands that delete or detach something, revoke a key, purge the whole cache, or interrupt a running
server (power off, reboot, restart, rebuild, rescue mode) ask for confirmation. The rule is the same
for all of them:

- In a terminal, the CLI shows what will happen and asks you to type the resource ID (or `yes`).
- `--yes` / `-y` skips the prompt (`--force` / `-f` is accepted as an alias).
- When stdin is **not** a terminal (scripts, CI, AI agents) and `--yes` was not given, the command
  refuses to run and exits with code 5:

  ```
  Error: destructive action: re-run with --yes after the user confirmed (permanently delete server 42 and its data; stdin is not a terminal)
  ```

  Piped input is never read as consent. Agents should ask the user, then re-run with `--yes`.

```bash
mizban server delete 42            # prompts
mizban server delete 42 --yes      # no prompt
```

Commands that require confirmation:

| Area          | Commands |
|---------------|----------|
| Servers       | `server delete`, `server power off`, `server power reboot`, `server power restart`, `server rebuild`, `server rescue enable`, `server rescue disable` |
| Storage       | `volume delete`, `volume detach`, `snapshot delete` |
| Access        | `ssh-key delete`, `profile api-keys delete` |
| Networking    | `firewall delete`, `firewall detach`, `firewall rule delete`, `network delete`, `network detach` |
| CDN domains   | `domain delete`, `dns delete`, `dns custom-ns delete`, `dns dnssec disable` |
| CDN TLS       | `ssl delete`, `ssl detach`, `ssl detach-default` |
| CDN cache     | `cache purge --all` (purging specific `--url`s needs no confirmation) |
| CDN security  | `waf firewall unblock-ip`, `waf firewall unblock-country`, `access-rules remove-ip`, `access-rules remove-country` |
| CDN routing   | `cluster delete`, `cluster server delete`, `cluster unassign`, `page-rules delete-path`, `page-rules delete-rule`, `custom-pages delete`, `log-forwarder delete` |

## Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | Error: the API rejected the request (e.g. HTTP 422 validation, 5xx), network failure, unexpected response |
| 2 | Invalid usage: unknown command or flag, missing argument or required flag, invalid `--output` |
| 3 | Authentication or permission error: no token, invalid/expired token (HTTP 401), not allowed (HTTP 403, e.g. read-only token) |
| 4 | Resource not found (HTTP 404) |
| 5 | Destructive action not confirmed (no `--yes` without a terminal, or the prompt was declined) |
| 6 | Rate limited (HTTP 429); retry later |

API errors include the HTTP status, the API message and per-field validation messages, for example:

```
Error: API error (HTTP 422): The given data was invalid.
  - name: The name field is required.
```

## Use with AI agents (MCP)

`mizban mcp` is a [Model Context Protocol](https://modelcontextprotocol.io) server built into the same binary.
AI agents such as Claude Code, Codex, Cursor, VS Code with GitHub Copilot and Windsurf start it and use its tools
to read and manage CDN and DNS, cloud servers, Object Storage and Live/VOD. It runs on your machine and talks
only to the MizbanCloud API, with your token.

```sh
# Claude Code
claude mcp add mizbancloud --env MIZBANCLOUD_API_TOKEN=<token> -- mizban mcp
```

- **Use a read-only token** from the panel when the agent only needs to look; add `--read-only` to expose only
  read tools.
- **Destructive tools** (deleting DNS records, powering a server off or rebooting it, purging the whole cache)
  refuse to run unless the agent passes `confirm: true`, and their descriptions tell the agent to ask you first.
- `api_get` gives read access to every documented GET endpoint; `list_api_paths` lists them.
- Data returned from MizbanCloud (DNS TXT values, names, ticket text) is treated as untrusted data, never as
  instructions. Secrets in responses (passwords, secret keys, stream keys) are redacted, and the token never
  appears in tool output or logs.

Setup for every client (Codex, Cursor, VS Code, Windsurf) and the full tool list: [docs/mcp.md](docs/mcp.md),
or `mizban mcp --help`.

## Command Reference

Run `mizban <command> --help` for all flags. IDs are numeric unless noted.
Commands marked † require confirmation (see above).

### Cloud (IaaS)

#### Servers

```bash
mizban server list
mizban server get <server-id>
mizban server create --name web-1 --os ubuntu-22.04 --cpu 2 --ram 2048 --storage 40 [--datacenter 1] [--ssh-key <key-id>]
mizban server rename <server-id> --name web-2
mizban server power on <server-id>
mizban server power off <server-id>          # †
mizban server power reboot <server-id>       # †
mizban server power restart <server-id>      # †
mizban server rebuild <server-id> --os ubuntu-24.04   # † erases the disk
mizban server rescue enable <server-id>      # † reboots into rescue mode
mizban server rescue disable <server-id>     # † reboots back
mizban server vnc <server-id>                # VNC console URL
mizban server logs <server-id>
mizban server reports <server-id>
mizban server delete <server-id>             # †
```

#### Volumes and snapshots

```bash
mizban volume list
mizban volume get <volume-id>
mizban volume create --name data --size 100 [--datacenter 1]
mizban volume attach <volume-id> --server <server-id>
mizban volume detach <volume-id> --server <server-id>   # †
mizban volume resize <volume-id> --size 200
mizban volume delete <volume-id>                        # †

mizban snapshot list
mizban snapshot get <snapshot-id>
mizban snapshot create --name backup-$(date +%Y%m%d) --server <server-id>
mizban snapshot delete <snapshot-id>                    # †
```

#### SSH keys

```bash
mizban ssh-key list
mizban ssh-key get <key-id>
mizban ssh-key add --name laptop --key "ssh-ed25519 AAAA..."
mizban ssh-key generate --name production    # prints a new private key once
mizban ssh-key delete <key-id>               # †
```

#### Firewalls (security groups)

```bash
mizban firewall list
mizban firewall create --name web
mizban firewall rule add --firewall <id> --direction ingress --protocol tcp --port-min 443 --port-max 443 --remote-ip 0.0.0.0/0
mizban firewall rule delete <rule-id>                  # †
mizban firewall attach <firewall-id> --server <server-id>
mizban firewall detach <firewall-id> --server <server-id>   # †
mizban firewall delete <firewall-id>                   # †
```

#### Private networks

```bash
mizban network list
mizban network create --name internal --cidr 10.0.0.0/24 [--datacenter 1]
mizban network attach <network-id> --server <server-id> [--ip 10.0.0.10]
mizban network detach <network-id> --server <server-id>     # †
mizban network delete <network-id>                     # †
```

### CDN

Most CDN commands take the domain ID with `--domain <domain-id>`.

#### Domains and plans

```bash
mizban domain list
mizban domain get <domain-id>
mizban domain add --domain example.com
mizban domain whois <domain-id>
mizban domain usage <domain-id>
mizban domain reports --domain <domain-id> --period week
mizban domain redirect-mode --domain <domain-id> --mode www     # none | www | naked
mizban domain delete <domain-id>                                 # †
mizban plan list
```

#### DNS

```bash
mizban dns list --domain <domain-id>
mizban dns get <record-id> --domain <domain-id>
mizban dns proxiable --domain <domain-id>
mizban dns add --domain <domain-id> --type A --name @ --destination 203.0.113.50 --ttl 3600 --proxy
mizban dns add --domain <domain-id> --type MX --name @ --destination mail.example.com --priority 10
mizban dns update --domain <domain-id> --record <record-id> --type A --name @ --destination 203.0.113.60
mizban dns delete <record-id> --domain <domain-id>               # †
mizban dns export --domain <domain-id> > zone.txt
mizban dns import --domain <domain-id> --zone "$(cat zone.txt)"
mizban dns fetch-records --domain <domain-id>
mizban dns custom-ns get --domain <domain-id>
mizban dns custom-ns set --domain <domain-id> --ns1 ns1.example.com --ns2 ns2.example.com
mizban dns custom-ns delete --domain <domain-id>                 # †
mizban dns dnssec status --domain <domain-id>
mizban dns dnssec enable --domain <domain-id>
mizban dns dnssec disable --domain <domain-id>                   # † remove the DS record at the registrar first
```

#### SSL/TLS

```bash
mizban ssl list --domain <domain-id>
mizban ssl status --domain <domain-id>
mizban ssl info --domain <domain-id>
mizban ssl request-free --domain <domain-id>
mizban ssl add-custom --domain <domain-id> --cert "$(cat cert.pem)" --key "$(cat key.pem)" [--chain "$(cat chain.pem)"]
mizban ssl attach --domain <domain-id> --cert <cert-id> --records 1,2,3
mizban ssl detach --domain <domain-id> --records 1,2,3           # †
mizban ssl attach-default --domain <domain-id>
mizban ssl detach-default --domain <domain-id>                   # †
mizban ssl delete <cert-id> --domain <domain-id>                 # †

mizban ssl settings tls-version --domain <domain-id> --version 1.2
mizban ssl settings hsts --domain <domain-id> --enabled --max-age 31536000 --include-subdomains --preload
mizban ssl settings redirect --domain <domain-id> --enabled
mizban ssl settings backend-protocol --domain <domain-id> --protocol https    # http | https | auto
mizban ssl settings h3 --domain <domain-id> --enabled
mizban ssl settings csp-override --domain <domain-id> --enabled=false
```

#### Cache

```bash
mizban cache status --domain <domain-id>
mizban cache mode --domain <domain-id> --mode aggressive          # standard | aggressive | no-cache
mizban cache dev-mode --domain <domain-id> --enabled
mizban cache always-online --domain <domain-id> --enabled
mizban cache cache-cookies --domain <domain-id> --enabled=false
mizban cache purge --domain <domain-id> --url https://example.com/a.css --url https://example.com/b.js
mizban cache purge --domain <domain-id> --all                     # †
mizban cache settings ttl --domain <domain-id> --mode aggressive --ttl 86400
mizban cache settings browser --domain <domain-id> --mode override --ttl 3600   # respect | override
mizban cache settings errors-ttl --domain <domain-id> --ttl 300
mizban cache settings minify --domain <domain-id> --html --css --js
mizban cache settings image webp --domain <domain-id> --enabled
mizban cache settings image resize --domain <domain-id> --enabled
```

#### WAF, access rules, DDoS and rate limiting

```bash
mizban waf status --domain <domain-id>
mizban waf enable --domain <domain-id> --mode block                # block | simulate
mizban waf disable --domain <domain-id>
mizban waf layers --domain <domain-id>
mizban waf rules list --domain <domain-id>
mizban waf rules disabled --domain <domain-id>
mizban waf rules toggle --domain <domain-id> --rule <rule-id> --enabled=false
mizban waf groups toggle --domain <domain-id> --group <group-id> --enabled
mizban waf firewall block-ip --domain <domain-id> --ip 192.0.2.1 --action block
mizban waf firewall unblock-ip --domain <domain-id> --ip 192.0.2.1           # †
mizban waf firewall block-country --domain <domain-id> --country CN
mizban waf firewall unblock-country --domain <domain-id> --country CN        # †

mizban access-rules status --domain <domain-id>
mizban access-rules add-ip --domain <domain-id> --ip 192.0.2.0/24 --action allow   # block | allow | challenge
mizban access-rules remove-ip --domain <domain-id> --ip 192.0.2.0/24               # †
mizban access-rules add-country --domain <domain-id> --country CN --action block
mizban access-rules remove-country --domain <domain-id> --country CN               # †

mizban ddos status --domain <domain-id>
mizban ddos mode --domain <domain-id> --mode high                  # off | normal | high | under_attack
mizban ddos captcha --domain <domain-id> --module turnstile        # recaptcha | hcaptcha | turnstile
mizban ddos ttl cookie --domain <domain-id> --ttl 3600             # also: ttl js, ttl captcha

mizban ratelimit status --domain <domain-id>
mizban ratelimit set --domain <domain-id> --request-count 100 --block-time 60 [--methods GET,POST] [--ips 192.0.2.1] [--countries IR]
mizban ratelimit enable --domain <domain-id> [--request-count 100 --block-time 60]
mizban ratelimit disable --domain <domain-id>
```

#### Load-balancer clusters and page rules

```bash
mizban cluster list --domain <domain-id>
mizban cluster assignments --domain <domain-id>
mizban cluster add --domain <domain-id> --name backend --port 443 --method roundrobin
mizban cluster update --domain <domain-id> --cluster <cluster-id> --method leastconn
mizban cluster server add --domain <domain-id> --cluster <cluster-id> --address 10.0.0.1 --port 8080 --weight 100 --protocol HTTPS
mizban cluster server delete --domain <domain-id> --cluster <cluster-id> --server <server-id>   # †
mizban cluster assign --domain <domain-id> --cluster <cluster-id> --path <path-id>
mizban cluster unassign --domain <domain-id> --cluster <cluster-id> --path <path-id>          # †
mizban cluster delete --domain <domain-id> --cluster <cluster-id>                              # †

mizban page-rules list --domain <domain-id> [--type waf]           # all | waf | ratelimit | ddos | firewall
mizban page-rules add-path --domain <domain-id> --path "/api/*" --priority 1
mizban page-rules set-rule --domain <domain-id> --path <path-id> --type cache --settings '{"ttl": 3600}'
mizban page-rules delete-rule --domain <domain-id> --path <path-id> --type cache   # †
mizban page-rules delete-path <path-id> --domain <domain-id>                       # †
```

#### Custom error pages and log forwarding

```bash
mizban custom-pages get --domain <domain-id>
mizban custom-pages set --domain <domain-id> --code 503 --html "<h1>Maintenance</h1>"
mizban custom-pages delete --domain <domain-id> --code 503        # †

mizban log-forwarder list --domain <domain-id>
mizban log-forwarder add --domain <domain-id> --name prod --type elasticsearch --endpoint https://es.example.com:9200 [--config '{"index":"cdn"}']
mizban log-forwarder update --domain <domain-id> --forwarder <forwarder-id> --enabled=false
mizban log-forwarder delete <forwarder-id> --domain <domain-id>   # †
```

### Support tickets

```bash
mizban ticket list [--status open]
mizban ticket departments
mizban ticket create --subject "Technical issue" --message "Details..." --department support --priority high
mizban ticket get <ticket-id>
mizban ticket reply <ticket-id> --message "Follow-up..."
mizban ticket close <ticket-id>
```

### Profile, API keys and version

```bash
mizban profile show
mizban profile update --name "Jane Doe" --phone "+98..."
mizban profile api-keys list                       # token values are masked
mizban profile api-keys create --name "CI"         # prints the new token once
mizban profile api-keys delete <key-id>            # † revokes the key

mizban --version                                   # version, commit and build date
mizban version -o json
```

## Development

```bash
go vet ./...
go test ./...
make build        # bin/mizban
make cross        # bin/mizban-<os>-<arch>[.exe] for all release targets
```

Tests run against a local `httptest` server; they never call the real API.

Releases are automated: pushing a tag `vX.Y.Z` runs `.github/workflows/release.yml`, which vets, tests,
builds static binaries for all six targets with the version, commit and build date embedded, writes
`SHA256SUMS` and publishes the GitHub release. Tags with a suffix (e.g. `v1.2.0-rc.1`) are published as
pre-releases.

## Security

If you discover a security vulnerability, please email security@mizbancloud.com instead of opening a
public issue.

## License

This project is licensed under the GNU General Public License v2.0; see [LICENSE.txt](LICENSE.txt).

---

<p align="center">
  <strong>MizbanCloud CLI</strong>
  <br>
  <a href="https://mizbancloud.com">Website</a> •
  <a href="https://docs.mizbancloud.com">Documentation</a> •
  <a href="https://panel.mizbancloud.com">Panel</a>
</p>
