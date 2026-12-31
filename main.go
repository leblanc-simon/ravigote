// Command ravigote updates the dependencies of a list of projects.
package main

import (
	"os"

	"leblanc.io/ravigote/internal/cli"
)

func main() {
	os.Exit(cli.Main())
}
