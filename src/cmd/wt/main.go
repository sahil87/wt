package main

import (
	"fmt"
	"os"

	wt "github.com/sahil87/wt/internal/worktree"
	"github.com/spf13/cobra"
)

// version is the binary version, overridden via -ldflags "-X main.version=..." at build time.
var version = "dev"

func main() {
	os.Exit(withPing(version, os.Args[1:], execute))
}

// execute builds the command tree, runs the invocation, and returns the
// process exit code.
func execute() int {
	root := &cobra.Command{
		Use:   "wt",
		Short: "Git worktree management — create, list, open, delete worktrees",
		Long: `Git worktree management — create, list, open, delete worktrees.

Shell wrapper (recommended):
  To enable the "Open here" menu option (cd into a worktree in the current
  shell), add this to your shell profile:

    eval "$(wt shell-init zsh)"     # in ~/.zshrc
    eval "$(wt shell-init bash)"    # in ~/.bashrc`,
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.AddCommand(
		createCmd(),
		listCmd(),
		openCmd(),
		goCmd(),
		deleteCmd(),
		initCmd(),
		shellInitCmd(),
		updateCmd(),
		skillCmd(),
		helpDumpCmd(),
	)

	if err := root.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		return wt.ExitGeneralError
	}
	return wt.ExitSuccess
}
