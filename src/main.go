package main

import (
	"os"

	"asm/internal/cli"
)

// Set by make build/install; ordinary Go builds use embedded build information.
var buildVersion, buildCommit string

func main() { os.Exit(cli.Run(buildVersion, buildCommit)) }
