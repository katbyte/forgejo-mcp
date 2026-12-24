# Before changing anything

Out of the box every tool only reads. This is what to know before switching changes on.

- **Changes are off until switched on.** Tools that change something load only with `--enable-write`. Tools that delete something load only with `--enable-delete` as well.
- **`--ask` asks you first.** With it beside them, each change and delete waits for your yes at the client. A dry run, or a call without `confirm`, is not asked about.
- **A change can be tried first.** A change takes `dry_run` and says what it would do. A deletion, a transfer or a merge says what would happen, and does nothing until called with `confirm`.
- **What was changed is read back.** The answer is Forgejo's own record after the change, not what was sent. Where Forgejo quietly left something out, the answer says so: a protection rule keeps only users and teams that can write.
- **Asking twice changes nothing more.** A change already made says "nothing to do" rather than doing it again.
- **Deleting a repository takes its history with it.** Its issues, pull requests, wiki and releases go, and so does what people did there from their activity and heatmaps.
- **A renamed or moved repository leaves a redirect.** The old name answers "it has moved to" the new one. Given to a user, a repository waits for them to accept it, unless the token's user is an administrator.
- **A default webhook reaches every new repository.** `hook_create` with `instance` makes one, which is copied to each repository made after it, and is not listed once copied.
- **Some account settings cannot be read back.** Forgejo does not show whether a user may make organizations or git hooks, or their repository limit. `admin_user_edit` sends these as given and says so each time.
- **Secrets go in and never come out.** Action secrets and webhook secrets are sent and not shown back. An OAuth application's client secret is shown once, and every change to the application makes a new one.
- **Quotas bite.** A user or organization in a quota group with a limit reached cannot push or upload more. `audit_quota` finds them before that happens.

Forgejo does some things its API document does not say, and some it gets wrong. The tools check first and say so in their own descriptions. The details are in [api-defs/README.md](../api-defs/README.md).
