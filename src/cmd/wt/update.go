package main

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/sahil87/wt/internal/update"
	wt "github.com/sahil87/wt/internal/worktree"
)

func updateCmd() *cobra.Command {
	var skipBrewUpdate bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Self-update the wt binary",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			err := update.Run(skipBrewUpdate, version, cmd.OutOrStdout(), cmd.ErrOrStderr())
			// When delegating to `shll update wt`, shll already streamed its
			// own diagnostics; return a silent ExitCodeError carrying shll's
			// exact exit code.
			var delegatedErr *update.DelegatedExitError
			if errors.As(err, &delegatedErr) {
				return wt.NewExitError(delegatedErr.Code)
			}
			// internal/update writes its own single-line not-found diagnostic
			// to errOut before returning ErrBrewNotFound / ErrShllNotFound.
			// Return a silent ExitCodeError so the user sees only that single
			// line — bypassing cobra and main.go error printing.
			if errors.Is(err, update.ErrBrewNotFound) || errors.Is(err, update.ErrShllNotFound) {
				return wt.NewExitError(wt.ExitGeneralError)
			}
			return err
		},
	}
	// --skip-brew-update is the toolkit contract flag: the update standard
	// freezes the literal substring `--skip-brew-update` in `update --help`
	// (shll probes it via strings.Contains during the transition window), so
	// it MUST stay visible and non-deprecated. --no-brew-update is a visible
	// alias bound to the same bool variable (same type — a shared pointer is
	// correct); behavior is identical whichever is passed, and neither prints
	// a warning.
	cmd.Flags().BoolVar(&skipBrewUpdate, "skip-brew-update", false,
		"skip internal `brew update` tap-metadata refresh (Homebrew fallback only; no-op when delegating to shll)")
	cmd.Flags().BoolVar(&skipBrewUpdate, "no-brew-update", false,
		"alias for --skip-brew-update")
	return cmd
}
