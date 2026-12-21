// Command modharbor-docs writes the generated parts of the documentation
// site: the command reference pages, and (with -json) docs/json.md plus the
// JSON Schemas for every --json payload. Run it through
// "go generate ./internal/cli" or "make docs".
package main

import (
	"fmt"
	"os"

	"github.com/MohammadMD1383/modharbor/internal/cli"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "-json" {
		dir := "docs"
		if len(args) > 1 {
			dir = args[1]
		}
		if err := cli.WriteJSONDocs(dir); err != nil {
			fmt.Fprintln(os.Stderr, "modharbor-docs:", err)
			os.Exit(1)
		}
		return
	}
	dir := "docs/reference/commands"
	if len(args) > 0 {
		dir = args[0]
	}
	if err := cli.WriteReference(dir); err != nil {
		fmt.Fprintln(os.Stderr, "modharbor-docs:", err)
		os.Exit(1)
	}
}
