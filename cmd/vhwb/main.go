// Command vhwb is the VHWorkbench executable.
package main

import (
	"os"

	"github.com/vhqtvn/vh-workbench/internal/cli"
)

func main() { os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
