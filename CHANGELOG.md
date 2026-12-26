# Changelog

## Unreleased

### Added

- **`--ask` asks you before each change.** Beside `--enable-write`, each change and delete waits for your yes at the client.

### Changed

- **Built on go-kt 0.12.1 and pandorest 0.19.0.** Over HTTP it also serves clients on the newest MCP version.
- **One settings file, in your home folder.** Breaking: one in the current folder is no longer read; `--config` names another.
- **A name in the settings file that is no setting stops the start.** Before, it did nothing.
- **`LOG` works in the settings file,** and `--log` on the command line.
- **`--read-only` is gone.** Breaking: drop it, as every tool only reads unless `--enable-write` is given.

### Fixed

- **A mistyped settings line is no longer logged.** The error names the file, not the line, which may hold a key.

## 0.1.0 (2026-12-22)

First release: an MCP server, a command-line tool and a Go client for Forgejo.

### Added

- **265 tools for everything on a Forgejo.** Repositories, code, issues, pull requests, releases, wikis, Actions, packages, organizations, users and the server.
- **Eleven audits find what needs attention.** They load by default with four basics, and only read.
- **Nothing changes until switched on.** `--enable-write` and `--enable-delete`; every change can first say what it would do.
- **Tools come in groups.** `--toolsets` loads only what a session needs.
- **Secrets sent to Forgejo are never shown back.**
- **A Go client for every call of the Forgejo API,** usable alone; it reads all of a list, or any part, in one call.
- **Runs over stdio or HTTP,** set by flags, `FORGEJO_*` variables or a `.forgejo-mcp` file, or as a container image.
