# Development

```bash
make            # fmt + build
make check-all  # build + unit tests + both live suites (needs docker) + every linter
make generate   # import Forgejo's description of its API and regenerate sdk/forgejo
```

## Tests

`make test` is fast and needs no server. The first run fetches Forgejo's description of its API, which needs Docker that once.

Everything else runs against **a real Forgejo in Docker**, because a stub can only confirm what you already believed.

`.scripts/testenv.sh` starts a fresh Forgejo, of the release the client is built for, with one administrator. It switches on what Forgejo comes with switched off, such as quotas, repository flags and git hooks, so their tools can be tried. The suites make everything else themselves, and refuse to run on any server the script did not start. A test that needs jobs run starts Forgejo's own runner beside the server; the jobs run inside it, with no access to Docker.

| | Covers | Command |
|---|---|---|
| `acceptance/forgejo/` | the client: every read the API has, each kind of thing made, changed and removed, and Forgejo's own faults | `make testacc-sdk` |
| `acceptance/tools/` | every tool, journeys that chain them the way a session does, and the built binary | `make testacc-tools` |

```bash
make testacc        # both, each on its own throwaway server, torn down after
make cover          # all three suites, merged into one coverage number
```

A run of the tool suite fails when a registered tool was never seen to answer in it. Each suite says at its end how many of the 491 calls it sent; `-v` names the rest.

Between them the suites send every call but ten to a real server. Five are ActivityPub messages only another server sends. Three are old addresses with newer ones in their place, and one renders markdown the way another call does. The last adds an SSH key to the token's own user, which Forgejo allows only with a password.

## Releases

See [CONTRIBUTING.md](../CONTRIBUTING.md).
