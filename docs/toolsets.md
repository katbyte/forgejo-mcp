# Choosing which tools load

**The default is `core` and `audit`: 15 read-only tools, about 3,700 tokens.**

Every tool's description takes room in a client's context before anyone asks a question. So `--toolsets` / `FORGEJO_TOOLSETS` loads only the groups a session needs. `core` always comes along, because the other groups start from a repository it finds.

| toolset | what it is for | tools | with core | ~tokens |
|---|---|---|---|---|
| `core` *(default)* | the server, who the token is, and finding repositories | 4 | 4 | 1,000 |
| `audit` *(default)* | looking for what is wrong | 11 | 15 | 3,700 |
| `repos` | making, changing, giving away and deleting repositories | 13 | 17 | 5,000 |
| `repo-info` | what a repository shows about itself, and who stars and watches it | 13 | 17 | 2,800 |
| `repo-access` | who can reach a repository: collaborators, teams, deploy keys | 9 | 13 | 2,400 |
| `mirrors` | mirrors both ways, and keeping a fork up to date | 8 | 12 | 2,400 |
| `code` | branches, tags, commits, files and git's own objects | 29 | 33 | 6,600 |
| `protections` | who may push and merge to which branches, and make which tags | 6 | 10 | 2,600 |
| `issues` | issues and what is said and done on them | 25 | 29 | 6,200 |
| `labels` | labels and milestones | 9 | 13 | 2,700 |
| `time` | time spent on issues, by hand or by stopwatch | 5 | 9 | 1,900 |
| `pulls` | pull requests and their reviews | 19 | 23 | 5,300 |
| `releases` | releases and the files they offer | 9 | 13 | 2,700 |
| `wiki` | a repository's wiki | 5 | 9 | 1,800 |
| `hooks` | webhooks, and the scripts git runs on the server | 8 | 12 | 3,200 |
| `actions` | workflow runs, and their secrets, variables and runners | 13 | 17 | 3,900 |
| `packages` | the packages users and organizations publish | 4 | 8 | 1,600 |
| `notifications` | the token's user's notifications | 2 | 6 | 1,500 |
| `orgs` | organizations, their members and who they block | 13 | 17 | 2,900 |
| `teams` | an organization's teams, their members and repositories | 10 | 14 | 2,600 |
| `users` | other users: who they are, what they do, following and blocking | 8 | 12 | 2,000 |
| `account` | the token's own user: keys, addresses, tokens, settings | 18 | 22 | 3,400 |
| `admin` | running the server: users, scheduled tasks, repositories on disk | 15 | 19 | 3,900 |
| `quota` | how much storage is used, and the limits on it | 9 | 13 | 2,200 |
| `all` | everything | 265 | 265 | 51,000 |

Tokens are what the model sees: each tool's name, description and inputs, measured over a real `tools/list` at four bytes a token, with changes and deletions switched on.

`--toolsets` also takes a family, which is every tool whose name starts with it: `repo`, `issue`, `pull`, `branch`, `file` and so on.

```sh
FORGEJO_TOOLSETS=all FORGEJO_ENABLE_WRITE=true FORGEJO_ENABLE_DELETE=true   # every tool
FORGEJO_TOOLSETS=issues,pulls FORGEJO_ENABLE_WRITE=true                     # core, and working on issues and pull requests
FORGEJO_TOOLSETS=code,releases FORGEJO_ENABLE_WRITE=true                    # core, and changing code and releasing it
FORGEJO_TOOLSETS=pull                                                       # core, and every pull request tool that only reads
```

`forgejo-mcp tools` prints what the current flags would load, grouped by toolset, and needs no server:

```sh
forgejo-mcp tools                               # the default set
forgejo-mcp tools --toolsets all --enable-write # every tool but the ones that delete
forgejo-mcp tools -q                            # names only
```

## One tool more, or a few less

`--allow-tools` adds tools by name to whatever the toolsets load. With no toolset given, it loads only the tools it names. `--deny-tools` takes tools away.

Both take names, and patterns with a leading or trailing `*`. `--allow-tools` also takes `essential`: `server_info`, `repo_list` and `repo_get`.

Neither gets a tool that changes something past `--enable-write`.

```sh
FORGEJO_ALLOW_TOOLS=essential                                                           # the three essential tools and nothing else
FORGEJO_ENABLE_WRITE=true FORGEJO_TOOLSETS=core FORGEJO_ALLOW_TOOLS=issue_comment_add   # core, and commenting on an issue as well
FORGEJO_ENABLE_WRITE=true FORGEJO_TOOLSETS=pulls FORGEJO_DENY_TOOLS=pull_merge          # work on pull requests, never merge one
```
