package main

import (
	"os"

	"github.com/zaphosting/zapx-cli/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
