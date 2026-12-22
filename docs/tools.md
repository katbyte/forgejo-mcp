# Tools

There are 265 tools. They are named for what they act on: `repo_get`, `issue_create`, `pull_merge`.

A tool about a repository takes `repo` as `owner/name`. One about an organization takes `org`, and one about a user takes `user`, the token's own when left out.

This prints every tool with what it does, and needs no server:

```sh
forgejo-mcp tools --toolsets all --enable-write --enable-delete
```

Which of them load is chosen by group: see [toolsets.md](toolsets.md). What to know before letting them change something is in [changing-things.md](changing-things.md).

## Audits

Each audit is written up in [audits.md](audits.md).

`audit_all` (every audit, counts only: start here), `audit_mirrors` (mirrors that stopped working), `audit_actions` (failing workflows, stuck runs, runners offline), `audit_hooks` (webhooks switched off or sent in the open), `audit_quota` (out of storage, or nearly), `audit_pulls` (pull requests stuck), `audit_protections` (default branches no rule covers), `audit_access` (access worth a second look), `audit_users` (accounts worth a second look), `audit_repos` (repositories that look abandoned), `audit_branches` (branches that look forgotten)

## Server

`server_info` (connection, version, who the token is), `template_list` (the .gitignore files and licences a new repository can start with), `label_templates`, `markup_render` (Markdown as Forgejo shows it), `commit_signing_key` (the key the server signs its own commits with)

## Repositories

`repo_list`, `repo_get`, `repo_search`, `repo_create`, `repo_edit`, `repo_fork`, `repo_generate` (from a template repository), `repo_migrate` (brought here from elsewhere), `repo_topics_set`, `repo_avatar_set`, `repo_avatar_delete`, `repo_transfer`, `repo_transfer_accept`, `repo_transfer_reject`, `repo_delete`

`repo_activity`, `repo_languages`, `repo_editorconfig`, `repo_archive` (its files as one download), `repo_forks`, `repo_permission` (what a user may do there), `repo_star`, `repo_stargazers`, `repo_starred`, `repo_watch`, `repo_watchers`, `repo_watched`, `topic_search`

## Who can reach a repository

`repo_collaborators`, `repo_collaborator_set`, `repo_collaborator_remove`, `repo_teams`, `repo_team_add`, `repo_team_remove`, `repo_keys`, `repo_key_add`, `repo_key_delete` (deploy keys)

## Mirrors and forks

`repo_mirror_sync`, `repo_convert` (a pull mirror made an ordinary repository), `repo_push_mirrors`, `repo_push_mirror_add`, `repo_push_mirror_sync`, `repo_push_mirror_delete`, `repo_fork_status` (how far behind its parent), `repo_fork_sync`

## Code

`file_list`, `file_read`, `file_download`, `file_write`, `file_delete`, `file_commit` (several files as one commit), `file_patch` (a diff applied as one commit)

`branch_list`, `branch_get`, `branch_create`, `branch_rename`, `branch_delete`, `tag_list`, `tag_get`, `tag_create`, `tag_delete`

`commit_list`, `commit_get`, `commit_diff`, `commit_compare`, `commit_statuses`, `commit_status_set` (what a check found, as CI does), `commit_note_set`, `commit_note_delete`, `git_refs`, `git_tree`, `git_blob`

## Protection rules

`branch_protections`, `branch_protection_set`, `branch_protection_delete`, `tag_protections`, `tag_protection_set`, `tag_protection_delete`

## Issues

`issue_list`, `issue_search` (across every repository), `issue_get`, `issue_create`, `issue_edit`, `issue_labels`, `issue_delete`, `issue_assignable`, `issue_templates`

`issue_comments`, `issue_comment_add`, `issue_comment_edit`, `issue_comment_delete`, `issue_attachments`, `issue_attachment_add`, `issue_attachment_edit`, `issue_attachment_delete`, `issue_reactions`, `issue_react`

`issue_dependencies`, `issue_dependency_set` (what it waits on, or holds up), `issue_pinned`, `issue_pin`, `issue_subscribers`, `issue_subscribe`

## Labels and milestones

`label_list`, `label_create`, `label_edit`, `label_delete`, `milestone_list`, `milestone_create`, `milestone_edit`, `milestone_delete`

## Time

`issue_times`, `issue_time_add`, `issue_time_delete`, `issue_stopwatches`, `issue_stopwatch`

## Pull requests

`pull_list`, `pull_get`, `pull_files`, `pull_commits`, `pull_diff`, `pull_create`, `pull_edit`, `pull_update` (its branch brought up to date), `pull_merge`, `pull_automerge_cancel`

`pull_reviews`, `pull_reviewers`, `pull_review_request`, `pull_review_create`, `pull_review_comment_add`, `pull_review_submit`, `pull_review_dismiss`, `pull_review_comment_delete`, `pull_review_delete`

## Releases

`release_list`, `release_get`, `release_create`, `release_edit`, `release_delete`, `release_assets`, `release_asset_add`, `release_asset_edit`, `release_asset_delete`

## Wiki

`wiki_list`, `wiki_read`, `wiki_history`, `wiki_write`, `wiki_delete`

## Webhooks and git hooks

`hook_list`, `hook_create`, `hook_edit`, `hook_test`, `hook_delete` (a repository's, an organization's, the token's user's or the server's), `hook_git_list`, `hook_git_set`, `hook_git_delete` (scripts git runs on the server when pushed to)

## Actions

`action_runs`, `action_tasks`, `action_jobs` (waiting for a runner), `action_dispatch` (start a workflow by hand), `action_runners`, `action_runner_register`, `action_runner_delete`, `action_secrets`, `action_secret_set`, `action_secret_delete`, `action_variables`, `action_variable_set`, `action_variable_delete`

## Packages

`package_list`, `package_get`, `package_link` (shown under a repository), `package_delete`

## Notifications

`notification_list`, `notification_mark` (read, unread or pinned)

## Organizations and teams

`org_list`, `org_get`, `org_activity`, `org_create`, `org_edit`, `org_avatar_set`, `org_avatar_delete`, `org_delete`, `org_members`, `org_member_show` (shown to everyone or hidden), `org_member_remove`, `org_blocks`, `org_block`

`team_list`, `team_create`, `team_edit`, `team_delete`, `team_members`, `team_member_add`, `team_member_remove`, `team_repos`, `team_repo_add`, `team_repo_remove`

## Users

`user_get`, `user_search`, `user_activity`, `user_heatmap`, `user_follows`, `user_follow`, `user_blocks`, `user_block`

## The token's own account

`account_settings`, `account_settings_edit`, `account_avatar_set`, `account_avatar_delete`, `email_list`, `email_add`, `email_delete`, `ssh_key_list`, `ssh_key_delete`, `gpg_key_list`, `gpg_key_add`, `gpg_key_verify`, `gpg_key_delete`, `token_list`, `oauth_app_list`, `oauth_app_create`, `oauth_app_edit`, `oauth_app_delete` (applications that sign people in through Forgejo)

## Running the server

`admin_user_list`, `admin_user_create`, `admin_user_edit`, `admin_user_delete`, `admin_user_key_add`, `admin_user_key_delete`, `admin_emails`, `admin_email_delete`, `admin_cron_list`, `admin_cron_run`, `admin_repo_flags`, `admin_repo_flags_set`, `admin_unadopted_list`, `admin_unadopted_adopt`, `admin_unadopted_delete` (repositories on disk Forgejo does not know of)

## Quotas

`quota_get`, `quota_items` (what takes the room), `admin_quota_groups`, `admin_quota_group_create`, `admin_quota_group_set`, `admin_quota_group_delete`, `admin_quota_rules`, `admin_quota_rule_set`, `admin_quota_rule_delete`
