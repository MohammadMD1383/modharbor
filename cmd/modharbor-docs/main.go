// Command modharbor-docs writes the command reference pages for the
// documentation site. Run it through "go generate ./internal/cli" or
// "make docs".
package main

import (
	"fmt"
	"os"

	"github.com/MohammadMD1383/modharbor/internal/cli"
)

func main() {
	dir := "docs/reference/commands"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := cli.WriteReference(dir); err != nil {
		fmt.Fprintln(os.Stderr, "modharbor-docs:", err)
		os.Exit(1)
	}
}
