// Package workarounds is what is forgejo-mcp's own about generating its client: the one service pandorest generates here, and a named fix for each
// thing Forgejo's API document gets wrong. The generator itself is github.com/katbyte/pandorest.
package workarounds

import (
	"time"

	"github.com/katbyte/pandorest/config"
	pandorest "github.com/katbyte/pandorest/importer/workarounds"
)

// Service is the name the document, its definitions and every workaround carry.
const Service = "forgejo"

// Services is the one API generated here.
var Services = []config.Service{{
	Name:     Service,
	Package:  "forgejo",
	Output:   "sdk/forgejo",
	Document: config.SwaggerDocument,
	// every operation has an operationId Forgejo's own code is written against (repoGet, issueListIssues), so the methods are named from those
	Naming:        config.OperationIDNaming,
	PathPrefix:    "/api/v1",
	Auth:          "Bearer",
	ClientService: "service",
	FormFields:    true,
	// an upload's file and the text beside it are options, and the client builds the form it is sent as
	UploadFields: true,
	// a list is paged by page number and size, and says how long it is in X-Total-Count where it says at all, or in total_count where its answer
	// is an object: each gets a method that reads it whole, and one that reads a window of it with that count
	Paging:  &config.Paging{Start: "page", Limit: "limit", ByPage: true, TotalHeader: "X-Total-Count", Total: "total_count"},
	Windows: true,
	// a date is written as RFC 3339, with the server's own offset
	Dates: config.Dates{Send: time.RFC3339},
	// Forgejo keeps what an edit leaves out and clears a field sent empty (a description, a milestone of 0), so these are sent as given, empty too
	KeepNull: []string{
		"EditRepoOption.*", "EditOrgOption.*", "EditUserOption.*", "UserSettingsOptions.*", "EditLabelOption.*", "EditMilestoneOption.*", "EditIssueOption.*",
		"EditPullRequestOption.*", "EditReleaseOption.*", "EditTeamOption.*", "EditBranchProtectionOption.*", "EditTagProtectionOption.*", "EditQuotaRuleOptions.*",
		// a quota rule's limit of 0 allows nothing, and Forgejo refuses a rule made without a limit, so a 0 has to go out
		"CreateQuotaRuleOptions.limit",
	},
}}

// All is every workaround, in the order they are applied.
var All = []pandorest.Workaround{archiveFile, activityPubAnswers, transferPending{}, mergeScheduled{}, contentsAnswers, createdStatus, notCreatedStatus, unadoptedQuery{}, repeatedLists{}}
