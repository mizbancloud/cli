package main

import (
	"os"

	"github.com/mizbancloud/cli/pkg/cli"
)

func main() {
	os.Exit(cli.Execute())
}
