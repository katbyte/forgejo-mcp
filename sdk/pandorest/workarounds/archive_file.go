package workarounds

import pandorest "github.com/katbyte/pandorest/importer/workarounds"

// archiveFile gives a repository's archive the answer it is: a file, a zip, a tar.gz or a git bundle as the name asked for says.
var archiveFile = pandorest.UndeclaredAnswers(pandorest.About{
	Name:    Service + "-archive-file",
	Service: Service,
	Bug:     "GET /repos/{owner}/{repo}/archive/{archive} answers a file, a zip, a tar.gz or a git bundle as the name asked for says, and declares a 200 with nothing of what it holds: Swagger 2.0 says a file with a schema of type file, which it leaves out.",
}, map[string]pandorest.Answer{
	"GET /api/v1/repos/{owner}/{repo}/archive/{archive}": pandorest.File("application/octet-stream"),
})
