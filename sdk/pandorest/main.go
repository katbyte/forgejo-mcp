// Command pandorest generates sdk/forgejo from Forgejo's API document, with github.com/katbyte/pandorest: the document is imported into definitions
// under api-defs, fixing what it gets wrong on the way (see workarounds), and the client is written from those. The document is the one a Forgejo of
// the pinned release serves at /swagger.v1.json, kept in api-defs as it was served.
//
// It is run from the repository root, as the make targets do:
//
//	go run ./sdk/pandorest import     # the document -> api-defs/forgejo-<version>/
//	go run ./sdk/pandorest generate   # the definitions -> sdk/forgejo
//	go run ./sdk/pandorest diff       # what a refreshed document changes
//	go run ./sdk/pandorest check      # the definitions match the document, and every operation has a method
package main

import (
	"github.com/katbyte/forgejo-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pandorest"
)

func main() {
	pandorest.Main(config())
}

// config is what forgejo-mcp generates its client from.
func config() pandorest.Config {
	return pandorest.Config{Services: workarounds.Services, Workarounds: workarounds.All}
}
