package main

import (
	"os"

	"github.com/aascer39/spcli/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
