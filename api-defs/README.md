# api-defs

How the Forgejo API document is fetched, the definitions imported from it, and what the server does that the document does not say.

## The document

**Where it comes from:** a running Forgejo. **What is committed:** the pin, the definitions and the generated client. **What is not:** the document.

Every Forgejo serves a description of its own API at `/swagger.v1.json`, to anyone who asks. It is Swagger 2.0, which pandorest reads as well as OpenAPI 3. `api-defs/get.sh` starts a throwaway server of the pinned image, asks it for the document and removes it again. What it fetches is held to the checksum in the pin, so what the client is made from is what was reviewed.

| File | Source | Version |
|---|---|---|
| `forgejo-swagger.pin` | written by `api-defs/get.sh --repin` | the version, the image that serves the document, and the sha256 of its content |
| `forgejo-swagger-15.0.14.json` (fetched, not committed) | what a `codeberg.org/forgejo/forgejo:15.0.14` server serves at `/swagger.v1.json` | Forgejo API 15.0.14 - 314 paths, 491 operations |
| `forgejo-15.0.14/` | imported from the document by `make generate` | 491 operations, 233 models |

```bash
make spec              # fetch the pinned document unless it is already on disk; the targets below that read it do this first
make generate          # import + generate
make spec-refresh      # start the newest Forgejo of the pinned release, pin the document it serves, regenerate, and print what changed
make pandorest-diff    # what the document changes against its checked-in definitions, breaking changes marked
make apicheck          # the definitions match the document, and every operation has a method
make gencheck          # regenerate, fail if anything is uncommitted
```

To move to a newer Forgejo, run `make spec-refresh`, review the diff it prints, run the tests and commit. A workaround whose fault the new document fixes fails the import and names itself; delete it.

The document is a description of intent, not of behaviour: the live suites (`acceptance/forgejo/`, `acceptance/tools/`) are what prove the shapes against a real server, and what they found is recorded below.

## How the client is made from it

- **Methods are named from Forgejo's own names for its calls.** `GET /repos/{owner}/{repo}` is `repoGet` in the document and `RepoGet` in the client.
- **An empty value is sent.** Forgejo keeps what an edit leaves out and clears a field sent empty, so an edit's fields go out as given: an empty description clears it, a milestone of 0 takes it off.
- **Dates go out as RFC 3339.**

## Where the document is wrong

Fixed in the generated client by the importer's workarounds (`sdk/pandorest/workarounds`). Each checks its fault is still in the document and fails the import once it is not. Each is shown against a live server in `acceptance/forgejo/workarounds_test.go`.

- **`forgejo-archive-file`: a repository's archive declares nothing of what it is.** It is a file: a zip, a tar.gz or a git bundle as the name asked for says.
- **`forgejo-activitypub-answers`: the ActivityPub reads declare one field, of the wrong type.** `@context` is sent as a list, not a text, beside an actor, an activity or a note of its own shape. Each is handed back as it came.
- **`forgejo-transfer-pending`: a transfer that waits for its recipient answers 201.** The document declares only the 202 of one done at once.
- **`forgejo-merge-scheduled`: a merge put off until checks pass answers 201.** The document declares only the 200 of a merge done now.
- **`forgejo-contents-answers`: a folder's contents are a list.** The document declares one entry, which is what a file answers.
- **`forgejo-created-status`: three calls answer 201 where 200 is declared.** Applying a patch, and taking away what an issue blocks or depends on.
- **`forgejo-not-created-status`: three calls answer 204 or 200 where 201 is declared.** Unlinking a package, taking a rule out of a quota group, and proving a GPG key.
- **`forgejo-unadopted-query`: the filter for repositories on disk is named `query`, not `pattern`.** Sent as `pattern`, it is dropped and every repository comes back. It takes `owner/name`, each of which may hold a `*`.
- **`forgejo-repeated-lists`: a run's and a task's status filter is sent once per value.** Sent once with the values joined by commas, as declared, two values are refused as one unknown one.

## What Forgejo does that it does not say

Faults of Forgejo's own, and behaviour its document leaves out. The tools step around each, and say so where it matters.

**Shown against a live server in `acceptance/forgejo/bugs_test.go`:**

- **A GPG key whose id starts with 0 cannot be proved once added.** Forgejo drops the 0 and then cannot find the key, and answers 500. Added with its signature, it is proved as it is added; `gpg_key_verify` says to do that.

**Stepped around by the tools, and covered by their live tests:**

- **A push mirror that fails to push answers a bare 500.** What the other end said is in the mirror's last error, which `repo_push_mirror_sync` reads.
- **An organization's public members include hidden ones,** when a member asks. `org_members` checks each.
- **A team given access part by part is reported as read,** though its members can push. `repo_permission` says so.
- **A protection rule drops users and teams that cannot write, without a word.** `branch_protection_set` says who was dropped.
- **A webhook drops an event name it does not know, without a word.** `hook_create` checks the names first.
- **A page is cut to the server's most rows, without a word.** The client's list methods learn that size from the answer and read on past it.
- **A repository's flags given twice answer 500.** `admin_repo_flags_set` sends each once.
- **A wiki turned off says only that it found nothing.** `wiki_read` and `wiki_write` say it is off.
- **Merging answers "try again later" for a moment after a push,** while Forgejo checks the pull request. `pull_merge` tries again.
- **An administrator's transfer is done at once.** Anyone else's to a user waits for them to accept, and `repo_transfer` says which.
- **An OAuth application gets a new secret on every edit.** `oauth_app_edit` shows the new one, once.
- **Deleting a GPG key that is not there answers 204.** `gpg_key_delete` reads the key first.
- **A wrong token is refused everywhere, even on `/version`.** `forgejo-mcp info` tells it from a server that cannot be reached.

**Seen, and left as they are:**

- **Making or revoking an access token, or adding an SSH key to one's own user, needs a password.** A token is refused, so there are no tools for them.
- **A push mirror to an address that cannot be found answers 401.**
- **A circular issue dependency answers 500,** where a refusal is meant.
- **A user in any organization cannot be deleted without purging.**
- **Making an organization for a user barred from making them answers 500.**
- **An organization's quota attachments answer 500** after a comment with an attachment is deleted.
- **Markdown rendered as a comment links issue references wrongly.**
