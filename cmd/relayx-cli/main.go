package main

import (
	"context"
	"fmt"
	"os"

	"github.com/relayx/internal/cli"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	// Create root command with version info
	rootCmd := cli.NewRootCommand(&cli.VersionInfo{
		Version: version,
		Commit:  commit,
		Date:    date,
	})

	// Execute the command
	if err := rootCmd.ExecuteContext(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
