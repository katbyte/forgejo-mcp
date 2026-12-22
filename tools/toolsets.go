package tools

import mcpregistry "github.com/katbyte/go-kt/mcp/registry"

// Toolsets group the tools by the job someone is doing, so a client can load a working subset instead of all of them: every tool's definition (name,
// description, input schema) is spent from a client's context before anyone has asked a question.
//
// "all" is every tool, which is what the library does when no toolset is asked for; the forgejo-mcp binary defaults to core and audit instead (see
// cli.FlagData.ToolOptions). --toolsets also takes a resource family - repo, issue, pull - which is every tool with that prefix.
//
// Every tool belongs to exactly one set (TestToolsetsPartition proves it), and core is added to whatever else is asked for.
var Toolsets = map[string][]string{
	// enough to see what the Forgejo is, who the token is, and the repositories, issues and pull requests there are: the base every other set assumes
	mcpregistry.Core: {
		"server_info",
		"repo_list", "repo_search", "repo_get",
	},
	// what is wrong, or worth a second look, across the repositories, users and storage the token reaches; each audit only reads
	"audit": {
		"audit_all", "audit_mirrors", "audit_actions", "audit_hooks", "audit_quota", "audit_pulls", "audit_protections", "audit_access", "audit_users", "audit_repos", "audit_branches",
	},
	// what a repository shows about itself and who follows it: forks, languages, activity, stars, watchers, permissions, its archive
	"repo-info": {
		"repo_forks", "repo_languages", "repo_activity", "topic_search", "repo_stargazers", "repo_watchers", "repo_starred", "repo_watched", "repo_star", "repo_watch",
		"repo_editorconfig", "repo_permission", "repo_archive",
	},
	// who can reach a repository: collaborators, teams and deploy keys
	"repo-access": {
		"repo_collaborators", "repo_collaborator_set", "repo_collaborator_remove", "repo_teams", "repo_team_add", "repo_team_remove", "repo_keys", "repo_key_add", "repo_key_delete",
	},
	// a repository's code: branches, tags, commits and their statuses and notes, files, and git's own objects
	"code": {
		"branch_list", "branch_get", "branch_create", "branch_rename", "branch_delete", "tag_list", "tag_get", "tag_create", "tag_delete",
		"commit_list", "commit_get", "commit_diff", "commit_compare", "commit_note_set", "commit_note_delete", "commit_statuses", "commit_status_set",
		"file_list", "file_read", "file_download", "file_write", "file_delete", "file_commit", "file_patch", "git_refs", "git_tree", "git_blob",
		"commit_signing_key", "markup_render",
	},
	// who may push and merge to which branches, and make which tags
	"protections": {
		"branch_protections", "branch_protection_set", "branch_protection_delete", "tag_protections", "tag_protection_set", "tag_protection_delete",
	},
	// issues, and what is said and done on them; pull requests are issues too, so these work on them as well
	"issues": {
		"issue_list", "issue_search", "issue_get", "issue_create", "issue_edit", "issue_delete", "issue_comments", "issue_comment_add", "issue_comment_edit", "issue_comment_delete",
		"issue_reactions", "issue_react", "issue_attachments", "issue_attachment_add", "issue_attachment_edit", "issue_attachment_delete", "issue_labels",
		"issue_dependencies", "issue_dependency_set", "issue_pinned", "issue_pin", "issue_subscribers", "issue_subscribe", "issue_templates", "issue_assignable",
	},
	// releases and the files they offer
	"releases": {"release_list", "release_get", "release_create", "release_edit", "release_delete", "release_assets", "release_asset_add", "release_asset_edit", "release_asset_delete"},
	// a repository's wiki
	"wiki": {"wiki_list", "wiki_read", "wiki_history", "wiki_write", "wiki_delete"},
	// webhooks, and the scripts a repository's git runs on the server
	"hooks": {"hook_list", "hook_create", "hook_edit", "hook_delete", "hook_test", "hook_git_list", "hook_git_set", "hook_git_delete"},
	// Actions: workflow runs, and the secrets, variables and runners they use
	"actions": {
		"action_runs", "action_tasks", "action_jobs", "action_dispatch", "action_secrets", "action_secret_set", "action_secret_delete", "action_variables",
		"action_variable_set", "action_variable_delete", "action_runners", "action_runner_register", "action_runner_delete",
	},
	// the packages users and organizations publish
	"packages": {"package_list", "package_get", "package_link", "package_delete"},
	// the token's user's notifications
	"notifications": {"notification_list", "notification_mark"},
	// organizations: their settings, members, blocked users and activity
	"orgs": {
		"org_list", "org_get", "org_create", "org_edit", "org_delete", "org_avatar_set", "org_avatar_delete", "org_members", "org_member_remove", "org_member_show",
		"org_blocks", "org_block", "org_activity",
	},
	// an organization's teams, their members and the repositories they reach
	"teams": {
		"team_list", "team_create", "team_edit", "team_delete", "team_members", "team_member_add", "team_member_remove", "team_repos", "team_repo_add", "team_repo_remove",
	},
	// other users: who they are, what they do, who they follow, and blocking them
	"users": {"user_get", "user_search", "user_activity", "user_heatmap", "user_follows", "user_follow", "user_blocks", "user_block"},
	// the token's own user: SSH keys to read and remove, GPG keys, email addresses, tokens, sign-in applications, settings and picture
	"account": {
		"ssh_key_list", "ssh_key_delete", "gpg_key_list", "gpg_key_add", "gpg_key_verify", "gpg_key_delete", "email_list", "email_add", "email_delete",
		"token_list", "oauth_app_list", "oauth_app_create", "oauth_app_edit", "oauth_app_delete", "account_settings", "account_settings_edit", "account_avatar_set",
		"account_avatar_delete",
	},
	// running the server: its users, their keys and addresses, its scheduled tasks, repositories on disk it does not know of, and repository flags; each needs an administrator's token
	"admin": {
		"admin_user_list", "admin_user_create", "admin_user_edit", "admin_user_delete", "admin_user_key_add", "admin_user_key_delete", "admin_emails", "admin_email_delete",
		"admin_cron_list", "admin_cron_run", "admin_unadopted_list", "admin_unadopted_adopt", "admin_unadopted_delete", "admin_repo_flags", "admin_repo_flags_set",
	},
	// how much storage users and organizations take, and the limits an administrator holds them to
	"quota": {
		"quota_get", "quota_items", "admin_quota_rules", "admin_quota_rule_set", "admin_quota_rule_delete", "admin_quota_groups", "admin_quota_group_create",
		"admin_quota_group_set", "admin_quota_group_delete",
	},
	// pull requests and their reviews
	"pulls": {
		"pull_list", "pull_get", "pull_create", "pull_edit", "pull_merge", "pull_automerge_cancel", "pull_update", "pull_commits", "pull_files", "pull_diff", "pull_reviewers",
		"pull_review_request", "pull_reviews", "pull_review_create", "pull_review_submit", "pull_review_comment_add", "pull_review_comment_delete", "pull_review_dismiss",
		"pull_review_delete",
	},
	// the labels and milestones issues are sorted by
	"labels": {"label_list", "label_create", "label_edit", "label_delete", "label_templates", "milestone_list", "milestone_create", "milestone_edit", "milestone_delete"},
	// the time spent on issues, tracked by hand or by stopwatch
	"time": {"issue_times", "issue_time_add", "issue_time_delete", "issue_stopwatches", "issue_stopwatch"},
	// mirrors both ways, and keeping a fork up to date
	"mirrors": {
		"repo_mirror_sync", "repo_convert", "repo_push_mirrors", "repo_push_mirror_add", "repo_push_mirror_delete", "repo_push_mirror_sync", "repo_fork_status", "repo_fork_sync",
	},
	// making, changing, giving away and deleting repositories, and what they show about themselves
	"repos": {
		"repo_create", "repo_generate", "repo_migrate", "repo_fork", "repo_edit", "repo_delete", "repo_transfer", "repo_transfer_accept", "repo_transfer_reject",
		"repo_topics_set", "repo_avatar_set", "repo_avatar_delete", "template_list",
	},
}

// ToolsetOrder is the order a listing shows the sets in: the base first.
var ToolsetOrder = []string{mcpregistry.Core, "audit", "repos", "repo-info", "repo-access", "mirrors", "code", "protections", "issues", "labels", "time", "pulls", "releases", "wiki", "hooks", "actions", "packages", "notifications", "orgs", "teams", "users", "account", "admin", "quota"}

// EssentialTools is the curated preset selected by --allow-tools essential.
var EssentialTools = []string{
	"server_info", "repo_list", "repo_get",
}

// toolHints are what a tool tells a client about itself beyond its kind, in the MCP annotations' terms. A write tool is destructive when it can
// change or take away what was there and additive when it only ever adds; idempotent when calling it again with the same arguments changes nothing
// more. Every write tool has an entry, each decided on its own rather than taken from the kind; one missing fails TestEveryWriteToolIsHinted.
var toolHints = map[string]mcpregistry.Hints{
	// a repository is made, and nothing that was there is changed; a second by the same name is refused
	"repo_create":   {Additive: true},
	"repo_generate": {Additive: true},
	"repo_fork":     {Additive: true},
	// as repo_create, and the server reaches out to the address given, with the credentials given
	"repo_migrate": {Additive: true, SendsOut: true},
	// settings are set over what they were; given again, nothing more changes
	"repo_edit":       {Idempotent: true},
	"repo_topics_set": {Idempotent: true},
	"repo_avatar_set": {Idempotent: true},
	"repo_star":       {Idempotent: true},
	// access is set to what is asked; given again, nothing more changes
	"repo_collaborator_set": {Idempotent: true},
	"repo_team_add":         {Additive: true, Idempotent: true},
	// a key or a push mirror is added; a second the same is refused
	"repo_key_add":         {Additive: true},
	"repo_push_mirror_add": {Additive: true},
	// what is fetched or pushed is brought up to date; again, it is up to date already
	"repo_mirror_sync":      {Idempotent: true},
	"repo_push_mirror_sync": {Idempotent: true},
	"repo_fork_sync":        {Idempotent: true},
	// a branch, a tag or a status is added, and nothing that was there is changed; a second branch or tag by the same name is refused
	"branch_create":     {Additive: true},
	"tag_create":        {Additive: true},
	"commit_status_set": {Additive: true},
	// a branch takes a new name; the old one is gone, so again is refused
	"branch_rename": {},
	// set to what is asked; given again, nothing more changes
	"commit_note_set":       {Idempotent: true},
	"file_write":            {Idempotent: true},
	"branch_protection_set": {Idempotent: true},
	"tag_protection_set":    {Idempotent: true},
	// something new is added each time, and nothing there is changed
	"issue_create":         {Additive: true},
	"issue_comment_add":    {Additive: true},
	"issue_attachment_add": {Additive: true},
	"issue_time_add":       {Additive: true},
	"label_create":         {Additive: true},
	"milestone_create":     {Additive: true},
	// set to what is asked; given again, nothing more changes
	"issue_edit":              {Idempotent: true},
	"issue_comment_edit":      {Idempotent: true},
	"issue_attachment_edit":   {Idempotent: true},
	"issue_labels":            {Idempotent: true},
	"issue_react":             {Idempotent: true},
	"issue_dependency_set":    {Idempotent: true},
	"issue_pin":               {Idempotent: true},
	"issue_subscribe":         {Idempotent: true},
	"label_edit":              {Idempotent: true},
	"milestone_edit":          {Idempotent: true},
	"pull_create":             {Additive: true},
	"pull_review_create":      {Additive: true},
	"pull_review_comment_add": {Additive: true},
	"pull_edit":               {Idempotent: true},
	"pull_review_request":     {Idempotent: true},
	"pull_review_dismiss":     {Idempotent: true},
	"pull_automerge_cancel":   {Idempotent: true},
	// a merge, an update and a sent review change the branch or the pull request for good
	"pull_merge":               {},
	"pull_update":              {},
	"pull_review_submit":       {},
	"release_create":           {Additive: true},
	"release_asset_add":        {Additive: true},
	"release_edit":             {Idempotent: true},
	"release_asset_edit":       {Idempotent: true},
	"wiki_write":               {Idempotent: true},
	"hook_create":              {Additive: true},
	"action_dispatch":          {Additive: true},
	"action_runner_register":   {Additive: true},
	"action_secret_set":        {Idempotent: true},
	"action_variable_set":      {Idempotent: true},
	"package_link":             {Idempotent: true},
	"notification_mark":        {Idempotent: true},
	"org_create":               {Additive: true},
	"org_edit":                 {Idempotent: true},
	"org_avatar_set":           {Idempotent: true},
	"org_member_show":          {Idempotent: true},
	"org_block":                {Idempotent: true},
	"team_create":              {Additive: true},
	"team_edit":                {Idempotent: true},
	"team_member_add":          {Additive: true},
	"team_repo_add":            {Additive: true},
	"user_follow":              {Idempotent: true},
	"user_block":               {Idempotent: true},
	"gpg_key_add":              {Additive: true},
	"gpg_key_verify":           {Idempotent: true},
	"email_add":                {Additive: true, Idempotent: true},
	"oauth_app_create":         {Additive: true},
	"oauth_app_edit":           {},
	"account_settings_edit":    {Idempotent: true},
	"account_avatar_set":       {Idempotent: true},
	"admin_user_create":        {Additive: true},
	"admin_user_edit":          {Idempotent: true},
	"admin_user_key_add":       {Additive: true},
	"admin_unadopted_adopt":    {Additive: true},
	"admin_repo_flags_set":     {Idempotent: true},
	"admin_quota_rule_set":     {Idempotent: true},
	"admin_quota_group_create": {Additive: true},
	"admin_quota_group_set":    {Idempotent: true},
	"hook_edit":                {Idempotent: true},
	// a test has Forgejo post to the hook's receiver, wherever that is
	"hook_test": {SendsOut: true},
	// a git hook is a script the server runs on every push
	"hook_git_set": {Idempotent: true, Installs: true},
	// starting and stopping a stopwatch are different things each time
	"issue_stopwatch": {},
	// a commit is made each time
	"file_commit": {},
	"file_patch":  {},
	// a mirror stops being one, for good
	"repo_convert": {},
	"repo_watch":   {Idempotent: true},
	// a repository changes hands, or a transfer is answered; a second call is refused, since there is nothing left to give or answer
	// a read that writes what it downloads to a file on the machine this server runs on
	"repo_archive":         {WritesHere: true},
	"repo_transfer":        {},
	"repo_transfer_accept": {},
	"repo_transfer_reject": {},
}

// queueTools queues every tool, before any filtering.
func queueTools(r *registry) {
	registerServerTools(r)
	registerRepoTools(r)
	registerRepoWriteTools(r)
	registerRepoMoreTools(r)
	registerRepoAccessTools(r)
	registerRepoMirrorTools(r)
	registerBranchTools(r)
	registerTagTools(r)
	registerCommitTools(r)
	registerFileTools(r)
	registerGitTools(r)
	registerProtectionTools(r)
	registerLabelTools(r)
	registerIssueTools(r)
	registerIssueCommentTools(r)
	registerIssueMoreTools(r)
	registerIssueTimeTools(r)
	registerPullTools(r)
	registerPullReviewTools(r)
	registerReleaseTools(r)
	registerWikiTools(r)
	registerHookTools(r)
	registerGitHookTools(r)
	registerActionTools(r)
	registerActionSettingTools(r)
	registerPackageTools(r)
	registerNotificationTools(r)
	registerOrgTools(r)
	registerTeamTools(r)
	registerUserTools(r)
	registerAccountTools(r)
	registerAdminUserTools(r)
	registerAdminServerTools(r)
	registerQuotaTools(r)
	registerMiscTools(r)
	registerAuditTools(r)
}
