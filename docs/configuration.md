# Configuration

Every option can be passed as a command-line flag, an environment variable, or a line in a configuration file.

| Variable | Flag | Description |
|---|---|---|
| `FORGEJO_SERVER` | `--server`, `-s` | the address Forgejo answers on, with its sub-path if it has one, e.g. `https://git.example.com` |
| `FORGEJO_TOKEN` | `--token`, `-t` | a Forgejo access token, made under Settings, Applications |
| `FORGEJO_ENABLE_WRITE` | `--enable-write` | load the tools that change something; without it every tool only reads |
| `FORGEJO_ENABLE_DELETE` | `--enable-delete` | load the tools that delete as well; needs `--enable-write` |
| `FORGEJO_ASK` | `--ask` | ask the person at the client before each change or delete those two load; needs `--enable-write` |
| `FORGEJO_TOOLSETS` | `--toolsets` | the groups of tools to load, `core,audit` unless set; see [toolsets.md](toolsets.md) |
| `FORGEJO_ALLOW_TOOLS` | `--allow-tools` | load these tools too, by name or a pattern such as `repo_*` |
| `FORGEJO_DENY_TOOLS` | `--deny-tools` | never load these tools, by name or a pattern such as `*_delete` |
| `FORGEJO_LOG` | `--log` | log level (`WARN` default; `DEBUG`, `TRACE`, ...) |
| `FORGEJO_LISTEN` | `--listen` | serve over HTTP on this address (e.g. `:8080`) instead of stdio |
| `FORGEJO_AUTH_TOKEN` | `--auth-token` | the token clients must send over HTTP; required with `--listen` |
| `FORGEJO_ALLOW_NO_AUTH` | `--allow-no-auth` | serve HTTP with no token at all: anyone who can reach the port can use every tool |
| `FORGEJO_CONFIG` | `--config` | read settings from this file, in place of `~/.forgejo-mcp` |

## The access token

The tools act as the user the token belongs to, and can do only what that user and the token's scopes allow.

- **To look:** the `read` scopes, for repositories, issues, organizations, users, packages and notifications.
- **To change things:** the `write` scopes for the same.
- **To run the server:** the `admin` tools and `audit_users` need an administrator's token with the admin scope.

A tool refused for a scope says so. `forgejo-mcp info` shows who the token is and whether they are an administrator.

## Configuration file

A `.forgejo-mcp` file in your home directory holds settings. `--config` names another file to read in its place, and no file in the current directory is read. A name in the file that is no setting stops the start, and says which. Keys are the variable names, with or without the `FORGEJO_` prefix:

```env
SERVER=https://git.example.com
TOKEN=...
ENABLE_WRITE=true
```

A flag or an environment variable beats the file.

## Run as a service (HTTP transport)

`serve --listen :8080` serves MCP over HTTP at `/mcp`, with `GET /healthz` beside it, instead of stdio.

Clients must send `Authorization: Bearer <token>` with the value of `FORGEJO_AUTH_TOKEN`. The server will not start without one unless `FORGEJO_ALLOW_NO_AUTH=true`.

Register it from any machine:

```bash
claude mcp add --transport http forgejo http://forgejo-mcp:8080/mcp --header "Authorization: Bearer $FORGEJO_AUTH_TOKEN"
```

## Docker

Each release publishes an image for amd64 and arm64 to `ghcr.io/katbyte/forgejo-mcp`, tagged `vX.Y.Z`, `vX.Y` and `latest`.

`docker-compose.yml` runs it as an always-on service and reads its secrets from `.env`. Set `FORGEJO_SERVER` and `TZ` in the compose file, then:

```bash
cp .env.example .env      # fill in FORGEJO_TOKEN and FORGEJO_AUTH_TOKEN
docker compose up -d
```

`make docker` builds the same image from source. It runs as a non-root user and has a health check.

`docker run --rm ghcr.io/katbyte/forgejo-mcp info` checks the connection, with the `FORGEJO_*` variables passed by `-e`.
