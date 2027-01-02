# forgejo-mcp - a Forgejo MCP server, CLI and Go SDK

[![GitHub release](https://img.shields.io/github/v/release/katbyte/forgejo-mcp?color=blueviolet)](https://github.com/katbyte/forgejo-mcp/releases/latest)
[![Go Version](https://img.shields.io/github/go-mod/go-version/katbyte/forgejo-mcp?color=00ADD8)](https://github.com/katbyte/forgejo-mcp/blob/main/go.mod)
![build](https://github.com/katbyte/forgejo-mcp/actions/workflows/build.yaml/badge.svg)
![tests](https://github.com/katbyte/forgejo-mcp/actions/workflows/pr-acceptance.yaml/badge.svg)
![lint](https://github.com/katbyte/forgejo-mcp/actions/workflows/pr-golangci-lint.yaml/badge.svg)
[![coverage](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/katbyte/forgejo-mcp/badges/coverage.json)](https://github.com/katbyte/forgejo-mcp/actions/workflows/coverage.yaml)

Lets a model read and look after the repositories, issues, pull requests and everything else on a [Forgejo](https://forgejo.org) server, from any [MCP](https://modelcontextprotocol.io) client.

**Detection is code, correction is judgment.** Audits find what is wrong by fixed rules, the same way every time. Nothing is changed until you switch changes on, and a change can be previewed first.

## Install

```bash
go install github.com/katbyte/forgejo-mcp@latest
```

Every release is signed with cosign and carries a record of how it was built. To check a download, or the image:

```bash
gh attestation verify forgejo-mcp_*_linux_amd64.tar.gz --repo katbyte/forgejo-mcp
gh attestation verify oci://ghcr.io/katbyte/forgejo-mcp:latest --repo katbyte/forgejo-mcp
```

## Quick start

Make an access token in Forgejo under Settings, Applications, then register it with Claude Code:

```bash
claude mcp add forgejo -e FORGEJO_SERVER=https://git.example.com -e FORGEJO_TOKEN=... -- forgejo-mcp serve
```

Then ask "is anything broken in my repositories?".

`forgejo-mcp info` checks the connection from a shell. Every option, the token's scopes, the config file, serving over HTTP and the Docker image are in [docs/configuration.md](docs/configuration.md).

## What is in the box

- **Everything the token reaches.** A question covers every repository the token's user can see unless one is named.
- **Audits.** Eleven tools look across it all for what needs attention.
- **Secrets stay hidden.** A secret sent to Forgejo is never shown back. A new runner's token and an application's secret are shown once, when made.
- **Reads until told otherwise.** Nothing is changed without `--enable-write`, or deleted without `--enable-delete` as well.
- **A Go SDK.** `sdk/forgejo` has a method for every call in the Forgejo API. See [docs/sdk.md](docs/sdk.md).

There are 265 tools. They cover repositories, code, issues, pull requests, releases, wikis, webhooks, Actions, packages, organizations, users and running the server. Written against Forgejo 15.0.14.

## Audits

The audits load by default and only read. Start with `audit_all`, then call the audit whose count is not zero. Each name links to its full rules.

| Audit | What it finds, and what fixes it |
|---|---|
| [`audit_all`](docs/audits.md#audit_all) | A count for every audit. Start here. |
| [`audit_mirrors`](docs/audits.md#audit_mirrors) | Mirrors that stopped working. `repo_mirror_sync` and `repo_push_mirror_sync` try again and say why. |
| [`audit_actions`](docs/audits.md#audit_actions) | Failing workflows, runs stuck waiting, runners offline. `action_runs` shows a run; `action_runner_delete` removes a runner. |
| [`audit_hooks`](docs/audits.md#audit_hooks) | Webhooks switched off, or sending over plain http. `hook_edit` fixes one. |
| [`audit_quota`](docs/audits.md#audit_quota) | Out of storage, or nearly. `quota_items` lists what takes the room. |
| [`audit_pulls`](docs/audits.md#audit_pulls) | Pull requests that conflict or have sat untouched. `pull_update` brings one up to date. |
| [`audit_protections`](docs/audits.md#audit_protections) | Default branches no protection rule covers. `branch_protection_set` protects one. |
| [`audit_access`](docs/audits.md#audit_access) | Deploy keys that can push, admin collaborators, outsiders. `repo_key_delete` and `repo_collaborator_set` change them. |
| [`audit_users`](docs/audits.md#audit_users) | Administrators, and accounts not activated, never used or long unused. `admin_user_edit` changes one. |
| [`audit_repos`](docs/audits.md#audit_repos) | Repositories empty or long untouched, and ones on disk Forgejo does not know of. `repo_edit` archives one. |
| [`audit_branches`](docs/audits.md#audit_branches) | Branches with no commit for months. `branch_delete` removes one. |

## Changing things

Out of the box every tool only reads.

- `--enable-write` loads the tools that change something. `--enable-delete` loads the ones that delete something as well.
- `--ask` beside them has each change and delete wait for your yes at the client.
- A change takes `dry_run` and says what it would do. A deletion, transfer or merge does nothing until called with `confirm`.
- Some changes are bigger than they look: deleting a repository takes its history out of everyone's activity. Read [docs/changing-things.md](docs/changing-things.md) first.

## Tools

The default is `core` and `audit`: 15 read-only tools, about 3,700 tokens of a client's context. `--toolsets` loads more groups, up to `all`.

```sh
forgejo-mcp tools --toolsets all --enable-write --enable-delete   # print every tool with what it does
```

- [docs/tools.md](docs/tools.md): every tool, by what it acts on.
- [docs/toolsets.md](docs/toolsets.md): the groups, what each costs, and adding or leaving out single tools.

## How this is built

- **Every tool has a live test.** Each one must answer against a real Forgejo in Docker. CI fails otherwise.
- **The Go client covers the whole API.** CI fails if a call has no method. Its calls are sent to the same real server, except 10 of the 491: mostly messages only another server sends, and old addresses with newer ones in their place.
- **CI also runs** the unit tests, golangci-lint with gosec, govulncheck, CodeQL, a Trivy scan of the built binary and a check of the vendored dependencies.
- **Everything else is linted too:** the workflows (actionlint, zizmor, yamllint), shell scripts, markdown and spelling.

## More

- [docs/development.md](docs/development.md): building and testing.
- [CONTRIBUTING.md](CONTRIBUTING.md): how releases are cut.
- [CHANGELOG.md](CHANGELOG.md): what changed in each version.
- [api-defs/README.md](api-defs/README.md): what Forgejo's API does that it does not document.
