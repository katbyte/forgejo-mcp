package workarounds

import pandorest "github.com/katbyte/pandorest/importer/workarounds"

// createdStatus gives the calls that answer 201 the status they answer, where the document says 200.
var createdStatus = pandorest.WrongStatus(pandorest.About{
	Name:    Service + "-created-status",
	Service: Service,
	Bug:     "POST /repos/{owner}/{repo}/diffpatch makes a commit, and DELETE /repos/{owner}/{repo}/issues/{index}/blocks and /dependencies unlink two issues; all three answer 201 where the document declares 200, so a call that worked reads as refused.",
}, 200, map[int][]string{
	201: {
		"POST /api/v1/repos/{owner}/{repo}/diffpatch",
		"DELETE /api/v1/repos/{owner}/{repo}/issues/{index}/blocks",
		"DELETE /api/v1/repos/{owner}/{repo}/issues/{index}/dependencies",
	},
})
