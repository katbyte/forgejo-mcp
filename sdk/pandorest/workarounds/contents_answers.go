package workarounds

import pandorest "github.com/katbyte/pandorest/importer/workarounds"

// contentsAnswers gives a path's contents the two answers it has: one entry for a file, and the folder's entries for a folder.
var contentsAnswers = pandorest.WrongAnswers(pandorest.About{
	Name:    Service + "-contents-answers",
	Service: Service,
	Bug:     "GET /repos/{owner}/{repo}/contents/{filepath} answers one ContentsResponse for a file and a list of them for a folder, and declares the one alone, so a folder's answer cannot be read.",
}, map[string]pandorest.Correction{
	"GET /api/v1/repos/{owner}/{repo}/contents/{filepath}": {Declared: pandorest.Model("ContentsResponse"), Answers: pandorest.JSON()},
})
