# Audits

Eleven tools that look across everything the token reaches for what needs attention. They load by default and only read.

Start with `audit_all`. It gives a count for each audit. Then call the audit whose count is not zero.

## How every audit works

- **Everything the token reaches unless narrowed.** `owner` narrows an audit to one user's or organization's repositories, and `repo` to one repository. `audit_users` looks at the whole server and takes neither.
- **What could not be read is named.** It is listed under `failed` with why. Nothing in it was checked.
- **Each finding is one line.** It names the repository or owner, the thing, the check that failed as one word, and the same in a sentence. Where a tool takes the thing by number, the finding gives it as `id`.
- **The list is cut, the counts are not.** `limit` is 100 unless given, and 1,000 at most; `offset` reads on from the answer's `next_offset`. `total` and `by_check` count every finding.
- **Nothing to look at is not a clean bill.** `checked` says how many things were looked at. A total of 0 beside a `checked` of 0 means nothing was there.
- **Some things only an administrator sees.** Push mirrors, protection rules, hooks and collaborators are read only in repositories the token's user administers. The note says how many were passed over.

## audit_all

Runs every audit and gives only the counts.

- Each row names the audit, how many findings it has, how many of each check, and how long it took.
- The audits are listed with what is broken now first, then what is at risk, then what is only untidy.
- The repositories are listed once for all of them. Each is asked a few questions, so a server with many takes a while.

## audit_mirrors

Finds the mirrors that have stopped working.

| Check | What it means |
|---|---|
| `mirror_behind` | a pull mirror not brought up to date for three of its intervals and at least a day, most likely because its address or sign-in no longer works |
| `mirror_sync_off` | a pull mirror set never to be brought up to date by itself |
| `push_mirror_failing` | a push mirror's last push failed; the finding gives what the other end said |

**Then:** `repo_mirror_sync` tries a pull mirror again. `repo_push_mirror_sync` tries a push mirror and says why it fails. `repo_push_mirror_delete` removes one.

## audit_actions

Finds what is wrong with Actions.

| Check | What it means |
|---|---|
| `workflow_failing` | the latest run of a workflow on the default branch failed |
| `run_waiting` | a run has waited over an hour for a runner, most likely because none online takes its labels |
| `run_needs_approval` | a run from a fork's pull request has waited over an hour for someone to approve it |
| `runner_offline` | a runner that is not connected |

Runners are those of the repository or owner asked about. With neither, they are every runner of the server for an administrator, and the token's user's own otherwise.

**Then:** `action_runs` and `action_jobs` show a run and what it waits for. `action_runner_delete` removes a runner, by the `id` the finding gives.

## audit_hooks

Finds the webhooks that send nothing, or send it in the open.

| Check | What it means |
|---|---|
| `hook_off` | it is switched off, so nothing is sent to it |
| `hook_plain_http` | it sends over plain http to another machine, where what it sends can be read on the way |

The hooks of repositories, of the owner asked about, and with neither the token's user's own, its organizations' and for an administrator the server's.

**Then:** `hook_edit` switches one on or changes its address. `hook_delete` removes one.

## audit_quota

Finds who has run out of storage, or nearly has. Nothing is found when quotas are off.

| Check | What it means |
|---|---|
| `over_quota` | a rule's limit is reached and no other group allows more, so Forgejo refuses what would add to it, such as a push |
| `near_quota` | 90% of a rule's limit is used |

It looks at the owner asked about. With none, every user and organization for an administrator, and otherwise the token's user and its organizations.

**Then:** `quota_items` lists what takes the room. `admin_quota_rule_set` and `admin_quota_group_set` give more.

## audit_pulls

Finds open pull requests that are stuck. Archived repositories are passed over.

| Check | What it means |
|---|---|
| `not_mergeable` | it cannot be merged as it is: it conflicts, or there is nothing left to merge |
| `stale_pull` | nothing has happened on it for `days`, 90 unless given |

Forgejo calls a pull request not mergeable for a moment while it checks one just pushed to.

**Then:** `pull_update` brings a branch up to date. `pull_merge` merges one, and `pull_edit` with `closed` closes it.

## audit_protections

Finds repositories whose default branch no protection rule covers: `default_branch_unprotected`. Anyone who can write may push to it, rewrite its history and delete it.

Archived and empty repositories, forks and mirrors are passed over.

**Then:** `branch_protection_set` protects a branch.

## audit_access

Finds access worth a second look. Each is something to have decided, not necessarily a fault.

| Check | What it means |
|---|---|
| `deploy_key_writes` | a deploy key that can push, so whoever holds it can change the code |
| `collaborator_admin` | a collaborator who may administer the repository: its settings, hooks and who else may reach it |
| `outside_collaborator` | someone outside the organization owning the repository, given access to it directly |

**Then:** `repo_key_delete` removes a key, by the finding's `id`. `repo_collaborator_set` changes what someone may do, and `repo_collaborator_remove` takes them off.

## audit_users

Finds accounts worth a second look, across the whole server. Needs an administrator's token.

| Check | What it means |
|---|---|
| `admin` | an administrator, who can do anything on the server |
| `not_activated` | it cannot sign in until it is activated |
| `never_signed_in` | made more than `days` ago, 365 unless given, and never signed in on the web |
| `dormant` | last signed in on the web more than `days` ago |

An account used only with tokens, such as one for a build, never signs in on the web and is found too. Accounts barred from signing in are passed over for the last two.

**Then:** `admin_user_edit` changes an account. `admin_user_delete` removes it.

## audit_repos

Finds repositories that look abandoned.

| Check | What it means |
|---|---|
| `empty` | made more than a week ago and never pushed to |
| `untouched` | nothing has changed in it for `days`, 365 unless given; archived ones and mirrors are passed over |
| `unadopted` | for an administrator: a repository on the server's disk that Forgejo does not know of |

**Then:** `repo_edit` with `archived` archives one. `repo_delete` deletes it. `admin_unadopted_adopt` takes on an unadopted one, and `admin_unadopted_delete` removes it.

## audit_branches

Finds branches that look forgotten: `stale_branch`, a branch other than the default whose last commit is more than `days` old, 180 unless given.

Protected branches are passed over, and so are archived and empty repositories and mirrors. Whether its commits are already in the default branch is not checked.

**Then:** `commit_compare` shows what a branch has that the default does not. `branch_delete` deletes it.

## From a finding to a fix

```text
audit_all owner=<org>                             every audit over one organization, counted: where to look
audit_pulls owner=<org>                           which pull requests are stuck, each by number
pull_get repo=<owner/name> number=<n>             why: its branches, whether it can merge, who was asked to review
pull_update repo=<owner/name> number=<n>          bring its branch up to date
audit_all owner=<org>                             the count goes down as each is put right
```
