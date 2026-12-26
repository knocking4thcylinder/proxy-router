package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/knocking4thcylinder/proxy-router/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		var exit *cli.ElevationError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
}
