package testenv

import (
	"fmt"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/definitions"
	"github.com/katbyte/pandorest/sweep"
)

// Uncalled says how many of Forgejo's operations the calls reached and, with every, names each one they did not, so a suite run whole shows at its
// end what it leaves untried. It is run from a suite's folder, two below the repository's root.
func Uncalled(by string, calls []client.Call, every bool) string {
	svc, _ := config.Find(workarounds.Services, workarounds.Service)
	svc, err := svc.In("../..").Resolve()
	if err != nil {
		return "the operations never called could not be counted: " + err.Error() + "\n"
	}
	defs, err := definitions.Load(svc.Path(svc.Definitions))
	if err != nil {
		return "the operations never called could not be counted: " + err.Error() + "\n"
	}

	never := sweep.NeverCalled(defs, calls, nil)
	var b strings.Builder
	fmt.Fprintf(&b, "forgejo: %d of %d operations called by %s; -v names the rest\n", len(defs.Operations())-len(never), len(defs.Operations()), by)
	if every {
		for _, n := range never {
			b.WriteString("  " + n + "\n")
		}
	}

	return b.String()
}
