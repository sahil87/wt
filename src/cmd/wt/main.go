package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	wt "github.com/sahil87/wt/internal/worktree"
	"github.com/spf13/cobra"
)

// version is the binary version, overridden via -ldflags "-X main.version=..." at build time.
var version = "dev"

func main() {
	os.Exit(withPing(version, os.Args[1:], execute))
}

// newRootCmd constructs a fresh Cobra command tree with no shared flag state
// between invocations. Both execute() and `wt serve --stdio` call this factory.
func newRootCmd() *cobra.Command {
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
		serveCmd(),
	)

	return root
}

// mapRootError translates a root.Execute error into wt's process exit code and
// writes any unprinted diagnostic to errOut.
func mapRootError(err error, errOut io.Writer) int {
	if err == nil {
		return wt.ExitSuccess
	}
	var exitErr *wt.ExitCodeError
	if errors.As(err, &exitErr) {
		if !exitErr.Silent && exitErr.Err != nil {
			fmt.Fprintf(errOut, "%s\n", exitErr.Err)
		}
		return exitErr.Code
	}
	fmt.Fprintf(errOut, "%s\n", err)
	return wt.ExitGeneralError
}

// execute builds the command tree, runs the invocation, and returns the
// process exit code.
func execute() int {
	root := newRootCmd()
	return mapRootError(root.Execute(), os.Stderr)
}
