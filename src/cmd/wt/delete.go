package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	wt "github.com/sahil87/wt/internal/worktree"
	"github.com/spf13/cobra"
)

func deleteCmd() *cobra.Command {
	var (
		worktreeName   string
		deleteBranch   string
		deleteRemote   string
		noRemote       bool
		deleteAll      bool
		stashFlag      bool
		nonInteractive bool
		staleFlag      string
		dryRun         bool
	)

	cmd := &cobra.Command{
		Use:     "delete [worktree-names...]",
		Aliases: []string{"rm"},
		Short:   "Delete a git worktree",
		Long: `Delete one or more git worktrees with optional branch cleanup.

Positional arguments are interpreted as worktree names to delete.
Resolution order: --stale, --all, positional args, --worktree-name (deprecated), current worktree, interactive selection.

Pass --dry-run to preview what a real invocation would do — the exact
worktrees, branches, and stash/discard actions — without making any change
and without confirmation prompts. The preview shares the live decision path;
only the mutations are suppressed.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Apply defaults (deleteBranch "" = auto mode, handled by handleBranchCleanup).
			// --no-remote (real bool) supersedes the deprecated string
			// --delete-remote when explicitly set: types differ, so the two flags
			// cannot share a variable — the new bool wins via Changed(), else the
			// old string path is honored. Both funnel into the existing
			// deleteRemote "true"/"false" string consumed by handleBranchCleanup.
			if cmd.Flags().Changed("no-remote") {
				if noRemote {
					deleteRemote = "false"
				} else {
					deleteRemote = "true"
				}
			}
			if deleteRemote == "" {
				deleteRemote = "true"
			}

			if err := wt.ValidateGitRepo(); err != nil {
				return wt.ReturnError(wt.ExitGitError,
					"Not a git repository",
					"This command requires a git repository",
					"Navigate to a git repository and try again")
			}

			// Set up signal handling
			rb := wt.NewRollback()
			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
			defer func() {
				signal.Stop(sigCh)
				close(sigCh)
			}()
			go func() {
				if _, ok := <-sigCh; !ok {
					return
				}
				fmt.Fprintln(os.Stderr)
				rb.Execute()
				wt.ExitNow(130)
			}()

			stashMode := ""
			if stashFlag {
				stashMode = "stash"
			}

			// --stale mutex checks run before any git work or session setup so a
			// mis-typed threshold fails fast. cmd.Flags().Changed("stale") detects
			// the flag's presence (the bare form sets the 7d NoOptDefVal, so a nil
			// check on the value would not distinguish "absent" from "bare").
			staleRequested := cmd.Flags().Changed("stale")
			if staleRequested {
				// --stale + positional names: the space-separated --stale Nd form
				// parses Nd as a positional worktree name, so a positional alongside
				// --stale is almost always a mis-typed threshold. Convert it into a
				// loud, recoverable error (matching the --path↔--status idiom in
				// wt list) rather than silently mis-targeting.
				if len(args) > 0 {
					return wt.ReturnError(wt.ExitInvalidArgs,
						"--stale and worktree names are mutually exclusive",
						"--stale selects idle worktrees automatically; passing names alongside it is ambiguous",
						"Use '--stale=Nd' for the threshold (the '=' is required), e.g. wt delete --stale=30d")
				}
				// --stale + --delete-all: --delete-all already targets every
				// worktree, so combining the two is contradictory.
				if deleteAll {
					return wt.ReturnError(wt.ExitInvalidArgs,
						"--stale and --delete-all are mutually exclusive",
						"--delete-all already targets every worktree; --stale is a narrowing selector",
						"Use one of them, not both")
				}
			}

			// One terminal session spans every menu this invocation shows. The
			// delete flow chains menus (e.g. selection → uncommitted-changes →
			// unpushed-commits → final confirm), and a fresh reader per menu
			// would leave the previous menu's read-ahead pump orphaned on stdin,
			// stealing the next menu's first keystroke (see wt.MenuSession).
			session := wt.NewMenuSession()
			defer session.Close()

			if staleRequested {
				return handleDeleteStale(session, staleFlag, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun)
			}

			if deleteAll {
				return handleDeleteAll(session, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun)
			}

			if len(args) > 0 && worktreeName != "" {
				return wt.ReturnError(wt.ExitInvalidArgs,
					"Cannot mix positional arguments and --worktree-name",
					"Use either positional arguments or --worktree-name, not both",
					"Example: wt delete alpha bravo --non-interactive")
			}

			if len(args) > 0 {
				return handleDeleteMultiple(session, args, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun)
			}

			if worktreeName != "" {
				return handleDeleteByName(session, worktreeName, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun, rb)
			}

			if wt.IsWorktree() {
				return handleDeleteCurrent(session, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun, rb)
			}

			if nonInteractive {
				return wt.ReturnError(wt.ExitInvalidArgs,
					"No worktree specified",
					"In non-interactive mode, specify worktree names as arguments (or run from within a worktree)",
					"Example: wt delete my-feature --non-interactive")
			}

			return handleDeleteMenu(session, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun)
		},
	}

	cmd.Flags().StringVar(&worktreeName, "worktree-name", "", "Worktree to delete")
	// --branch is primary; --delete-branch is the deprecated alias bound to the
	// same string variable (same type — the auto/true/false tri-state stays a
	// string, so a shared pointer is correct).
	cmd.Flags().StringVar(&deleteBranch, "branch", "", "Delete the associated branch: true (always), false (never), auto (default — only if branch name matches worktree name)")
	cmd.Flags().StringVar(&deleteBranch, "delete-branch", "", "Delete the associated branch: true (always), false (never), auto (default — only if branch name matches worktree name)")
	cmd.Flags().MarkDeprecated("delete-branch", "use --branch instead")
	// --no-remote is a real bool superseding the deprecated string
	// --delete-remote (reconciled via Changed() in RunE — the types differ so
	// they cannot share a variable).
	cmd.Flags().BoolVar(&noRemote, "no-remote", false, "Do not delete the branch on the origin remote when the local branch is deleted (the remote branch is deleted by default)")
	cmd.Flags().StringVar(&deleteRemote, "delete-remote", "", "Delete the branch on the origin remote (via git push origin --delete) when the local branch is deleted (true by default)")
	cmd.Flags().MarkDeprecated("delete-remote", "use --no-remote instead")
	// --all / -a is primary; --delete-all is the deprecated alias bound to the
	// same bool variable. (-s is taken by --stash; -a is free.)
	cmd.Flags().BoolVarP(&deleteAll, "all", "a", false, "Delete all worktrees")
	cmd.Flags().BoolVar(&deleteAll, "delete-all", false, "Delete all worktrees")
	cmd.Flags().MarkDeprecated("delete-all", "use --all instead")
	cmd.Flags().BoolVarP(&stashFlag, "stash", "s", false, "Stash uncommitted changes before deleting")
	cmd.Flags().BoolVar(&nonInteractive, "non-interactive", false, "No prompts, use defaults")
	// --dry-run is long-only (constitution II — short flags only for common
	// interactive use; this is a preview/automation flag, precedent
	// --non-interactive). It applies to every target-resolution path and
	// suppresses only the leaf mutations, sharing the live decision path.
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview what would be deleted without making any change (no confirmation prompts)")
	cmd.Flags().StringVar(&staleFlag, "stale", "", "Select idle worktrees (filesystem mtime older than the threshold) for deletion. Bare --stale uses the 7d default; --stale=Nd overrides (e.g. --stale=30d). The '=' is required.")
	// NoOptDefVal lets bare `--stale` carry the 7d default without an argument;
	// `--stale=Nd` overrides. The value MUST use `=` — `--stale 30d` would parse
	// 30d as a positional worktree name (cobra.ArbitraryArgs), which the
	// stale↔positional mutex below converts into a loud error rather than a
	// silent mis-target.
	cmd.Flags().Lookup("stale").NoOptDefVal = "7d"

	cmd.Flags().MarkDeprecated("worktree-name", "use positional arguments instead")

	return cmd
}

func handleDeleteCurrent(session *wt.MenuSession, nonInteractive bool, deleteBranch, deleteRemote, stashMode string, dryRun bool, rb *wt.Rollback) error {
	if !wt.IsWorktree() {
		return wt.ReturnError(wt.ExitGeneralError,
			"Not in a worktree",
			"wt delete without --worktree-name only works from within a worktree",
			"Specify a worktree: wt delete --worktree-name <name>")
	}

	ctx, err := wt.GetRepoContext()
	if err != nil {
		return wt.ReturnError(wt.ExitGeneralError, "Cannot get repo context", err.Error(), "")
	}

	wtPath, err := wt.CurrentWorktreeTopLevel()
	if err != nil {
		return wt.ReturnError(wt.ExitGeneralError, "Cannot determine worktree path", err.Error(), "")
	}
	wtName := filepath.Base(wtPath)

	branch, err := wt.CurrentBranch()
	if err != nil {
		return wt.ReturnError(wt.ExitGeneralError, "Cannot determine current branch", err.Error(), "")
	}
	// A detached worktree reports the literal "HEAD" here; normalize it to the
	// same "(detached)" label the porcelain paths and `wt list` use.
	if wt.IsDetachedBranch(branch) {
		branch = wt.DetachedBranchLabel
	}

	fmt.Fprintf(os.Stderr, "Worktree: %s%s%s\n", wt.ColorBold, wtName, wt.ColorReset)
	fmt.Fprintf(os.Stderr, "Branch: %s\n", branch)
	fmt.Fprintf(os.Stderr, "Path: %s\n\n", wtPath)

	printDryRunHeader(dryRun)

	// Handle uncommitted changes
	if wt.HasUncommittedChanges() || wt.HasUntrackedFiles() {
		if err := handleUncommittedChanges(session, wtName, stashMode, nonInteractive, dryRun, rb); err != nil {
			return err
		}
	}

	// Check for unpushed commits (a detached worktree has no branch to push)
	if !wt.IsDetachedBranch(branch) && wt.HasUnpushedCommits(branch) {
		if err := handleUnpushedCommits(session, branch, nonInteractive, dryRun); err != nil {
			return err
		}
	}

	// Confirmation (skipped entirely under --dry-run — a preview needs no consent).
	if !nonInteractive && !dryRun {
		choice, err := session.Show("Delete this worktree?", []string{"Yes, delete"}, 0)
		if err != nil {
			return err
		}
		if choice == 0 {
			fmt.Fprintln(os.Stderr, "Cancelled.")
			return nil
		}
	}

	if dryRun {
		// Suppress the os.Chdir + removal + branch mutations; preview only.
		// The chdir is a prerequisite of live removal, so it is skipped too —
		// a dry-run must be side-effect-free.
		fmt.Printf("Would remove worktree: %s\n", wtName)
		handleBranchCleanup(branch, wtName, deleteBranch, deleteRemote, dryRun)
		return nil
	}

	// Change to main repo before deletion
	if err := os.Chdir(ctx.RepoRoot); err != nil {
		return wt.ReturnError(wt.ExitGeneralError, "Cannot change to main repo",
			fmt.Sprintf("Failed to cd to %s", ctx.RepoRoot),
			"Check if the main repository still exists")
	}

	fmt.Fprintln(os.Stderr, "Removing worktree...")
	if err := wt.RemoveWorktree(wtPath, true); err != nil {
		return wt.ReturnError(wt.ExitGitError, "Failed to remove worktree", err.Error(), "")
	}
	fmt.Fprintf(os.Stderr, "Deleted worktree: %s%s%s\n", wt.ColorGreen, wtName, wt.ColorReset)

	handleBranchCleanup(branch, wtName, deleteBranch, deleteRemote, dryRun)

	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "You are no longer in a valid directory.")
	fmt.Fprintf(os.Stderr, "Run: %scd %s%s\n", wt.ColorBold, ctx.RepoRoot, wt.ColorReset)

	return nil
}

// printDryRunHeader prints the one-line "Dry run" banner once per invocation
// (before any per-mutation preview line) when dryRun is set. All preview copy
// goes to stdout — the preview is the machine result the caller asked for
// (principle №2 / repo stdout=machine convention).
func printDryRunHeader(dryRun bool) {
	if dryRun {
		fmt.Println("Dry run — no changes will be made.")
	}
}

// previewDiscardWhenDirty emits the dry-run discard-hazard line for the
// ByName/Multiple/All paths, which target worktrees at arbitrary paths and force-
// remove them live (RemoveWorktree(..., true) discards uncommitted/untracked
// changes). Only the no-stash case is handled here — the stash case is surfaced
// by handleStashInDir's own "Would stash …" line. This keeps preview↔live aligned
// (R6): without --stash, a real invocation silently discards a dirty worktree's
// changes, so the preview must say so. Mirrors handleUncommittedChanges's wording
// (the current-worktree path's equivalent). No-op when not dirty or when stashing.
func previewDiscardWhenDirty(wtPath, stashMode string) {
	if stashMode == "stash" {
		return
	}
	if worktreeIsDirty(wtPath) {
		fmt.Println("Would discard uncommitted changes (use --stash to preserve them)")
	}
}

func handleDeleteByName(session *wt.MenuSession, name string, nonInteractive bool, deleteBranch, deleteRemote, stashMode string, dryRun bool, rb *wt.Rollback) error {
	if err := wt.ValidateGitRepo(); err != nil {
		return wt.ReturnError(wt.ExitGitError, "Not a git repository", err.Error(), "")
	}

	entries, err := listWorktreeEntries()
	if err != nil {
		return wt.ReturnError(wt.ExitGitError, "Cannot list worktrees", err.Error(), "")
	}

	var wtPath, branch string
	for _, e := range entries {
		if filepath.Base(e.path) == name {
			wtPath = e.path
			branch = e.branch
			break
		}
	}

	if wtPath == "" {
		return wt.ReturnError(wt.ExitGeneralError,
			fmt.Sprintf("Worktree '%s' not found", name),
			"No worktree with that name exists",
			"Use 'wt list' to see available worktrees")
	}

	fmt.Fprintf(os.Stderr, "Worktree: %s%s%s\n", wt.ColorBold, name, wt.ColorReset)
	fmt.Fprintf(os.Stderr, "Branch: %s\n", branch)
	fmt.Fprintf(os.Stderr, "Path: %s\n\n", wtPath)

	printDryRunHeader(dryRun)

	// Handle stash
	if stashMode == "stash" {
		handleStashInDir(wtPath, name, dryRun)
	}

	// Confirmation (skipped entirely under --dry-run).
	if !nonInteractive && !dryRun {
		choice, err := session.Show("Delete this worktree?", []string{"Yes, delete"}, 0)
		if err != nil {
			return err
		}
		if choice == 0 {
			fmt.Fprintln(os.Stderr, "Cancelled.")
			return nil
		}
	}

	if dryRun {
		previewDiscardWhenDirty(wtPath, stashMode)
		fmt.Printf("Would remove worktree: %s\n", name)
		handleBranchCleanup(branch, name, deleteBranch, deleteRemote, dryRun)
		return nil
	}

	fmt.Fprintln(os.Stderr, "Removing worktree...")
	if err := wt.RemoveWorktree(wtPath, true); err != nil {
		return wt.ReturnError(wt.ExitGitError, "Failed to remove worktree", err.Error(), "")
	}
	fmt.Fprintf(os.Stderr, "Deleted worktree: %s%s%s\n", wt.ColorGreen, name, wt.ColorReset)

	handleBranchCleanup(branch, name, deleteBranch, deleteRemote, dryRun)

	return nil
}

func handleDeleteMultiple(session *wt.MenuSession, names []string, nonInteractive bool, deleteBranch, deleteRemote, stashMode string, dryRun bool) error {
	ctx, err := wt.GetRepoContext()
	if err != nil {
		return wt.ReturnError(wt.ExitGeneralError, "Cannot get repo context", err.Error(), "")
	}

	// If running from inside a worktree that may be deleted, chdir to main repo
	// first. Skipped under --dry-run — nothing is removed, so a dry-run must not
	// change the process working directory either.
	if wt.IsWorktree() && !dryRun {
		if err := os.Chdir(ctx.RepoRoot); err != nil {
			return wt.ReturnError(wt.ExitGeneralError, "Cannot change to main repo",
				fmt.Sprintf("Failed to cd to %s", ctx.RepoRoot),
				"Check if the main repository still exists")
		}
	}

	entries, err := listWorktreeEntries()
	if err != nil {
		return wt.ReturnError(wt.ExitGitError, "Cannot list worktrees", err.Error(), "")
	}

	// Build lookup map: name -> rawEntry (excluding main worktree)
	entryMap := make(map[string]rawEntry)
	for _, e := range entries {
		if e.path == ctx.RepoRoot {
			continue
		}
		entryMap[filepath.Base(e.path)] = e
	}

	// Deduplicate names preserving order
	seen := make(map[string]bool)
	var unique []string
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			unique = append(unique, n)
		}
	}

	// Resolve all names upfront — fail-fast if any are invalid
	type wtInfo struct {
		name   string
		path   string
		branch string
	}
	var resolved []wtInfo
	var unresolved []string
	for _, n := range unique {
		if e, ok := entryMap[n]; ok {
			resolved = append(resolved, wtInfo{
				name:   n,
				path:   e.path,
				branch: e.branch,
			})
		} else {
			unresolved = append(unresolved, n)
		}
	}

	if len(unresolved) > 0 {
		for _, n := range unresolved {
			wt.PrintError(
				fmt.Sprintf("Worktree '%s' not found", n),
				"No worktree with that name exists",
				"Use 'wt list' to see available worktrees")
		}
		return wt.NewExitError(wt.ExitGeneralError)
	}

	// Display summary
	fmt.Fprintf(os.Stderr, "Worktrees to delete (%d):\n", len(resolved))
	for _, w := range resolved {
		fmt.Fprintf(os.Stderr, "  %s%s%s  (branch: %s, path: %s)\n", wt.ColorBold, w.name, wt.ColorReset, w.branch, w.path)
	}
	fmt.Fprintln(os.Stderr)

	printDryRunHeader(dryRun)

	// Single confirmation prompt (skipped entirely under --dry-run).
	if !nonInteractive && !dryRun {
		choice, err := session.Show(
			fmt.Sprintf("Delete these %d worktrees?", len(resolved)),
			[]string{"Yes, delete all"},
			0)
		if err != nil {
			return err
		}
		if choice == 0 {
			fmt.Fprintln(os.Stderr, "Cancelled.")
			return nil
		}
	}

	// Sequential deletion with continue-on-error
	for _, w := range resolved {
		fmt.Fprintf(os.Stderr, "\n--- Deleting: %s ---\n", w.name)
		fmt.Fprintf(os.Stderr, "Worktree: %s%s%s\n", wt.ColorBold, w.name, wt.ColorReset)
		fmt.Fprintf(os.Stderr, "Branch: %s\n", w.branch)
		fmt.Fprintf(os.Stderr, "Path: %s\n\n", w.path)

		// Handle stash per worktree
		if stashMode == "stash" {
			handleStashInDir(w.path, w.name, dryRun)
		}

		if dryRun {
			previewDiscardWhenDirty(w.path, stashMode)
			fmt.Printf("Would remove worktree: %s\n", w.name)
			handleBranchCleanup(w.branch, w.name, deleteBranch, deleteRemote, dryRun)
			continue
		}

		fmt.Fprintln(os.Stderr, "Removing worktree...")
		if err := wt.RemoveWorktree(w.path, true); err != nil {
			wt.Warn("failed to remove %s: %s", w.name, err)
			continue
		}
		fmt.Fprintf(os.Stderr, "Deleted worktree: %s%s%s\n", wt.ColorGreen, w.name, wt.ColorReset)
		handleBranchCleanup(w.branch, w.name, deleteBranch, deleteRemote, dryRun)
	}

	return nil
}

func handleDeleteAll(session *wt.MenuSession, nonInteractive bool, deleteBranch, deleteRemote, stashMode string, dryRun bool) error {
	ctx, err := wt.GetRepoContext()
	if err != nil {
		return wt.ReturnError(wt.ExitGeneralError, "Cannot get repo context", err.Error(), "")
	}

	// If in a worktree, cd to main repo. Skipped under --dry-run (no removal
	// happens, so the process working directory must not change either).
	if wt.IsWorktree() && !dryRun {
		if err := os.Chdir(ctx.RepoRoot); err != nil {
			return wt.ReturnError(wt.ExitGeneralError, "Cannot change to main repo",
				fmt.Sprintf("Failed to cd to %s", ctx.RepoRoot), "")
		}
	}

	entries, err := listWorktreeEntries()
	if err != nil {
		return wt.ReturnError(wt.ExitGitError, "Cannot list worktrees", err.Error(), "")
	}

	// Collect non-main worktrees
	type wtInfo struct {
		name   string
		path   string
		branch string
	}
	var worktrees []wtInfo
	for _, e := range entries {
		if e.path != ctx.RepoRoot {
			worktrees = append(worktrees, wtInfo{
				name:   filepath.Base(e.path),
				path:   e.path,
				branch: e.branch,
			})
		}
	}

	if len(worktrees) == 0 {
		fmt.Fprintln(os.Stderr, "No worktrees found.")
		return nil
	}

	fmt.Fprintf(os.Stderr, "Found %d worktree(s):\n", len(worktrees))
	for _, w := range worktrees {
		fmt.Fprintf(os.Stderr, "  %s\n", w.name)
	}
	fmt.Fprintln(os.Stderr)

	printDryRunHeader(dryRun)

	// Confirmation (skipped entirely under --dry-run).
	if !nonInteractive && !dryRun {
		choice, err := session.Show(
			fmt.Sprintf("Delete ALL %d worktree(s)?", len(worktrees)),
			[]string{"Yes, delete all"},
			0)
		if err != nil {
			return err
		}
		if choice == 0 {
			fmt.Fprintln(os.Stderr, "Cancelled.")
			return nil
		}
	}

	for _, w := range worktrees {
		fmt.Fprintf(os.Stderr, "\n--- Deleting: %s ---\n", w.name)
		fmt.Fprintf(os.Stderr, "Worktree: %s%s%s\n", wt.ColorBold, w.name, wt.ColorReset)
		fmt.Fprintf(os.Stderr, "Branch: %s\n", w.branch)
		fmt.Fprintf(os.Stderr, "Path: %s\n\n", w.path)

		if dryRun {
			previewDiscardWhenDirty(w.path, stashMode)
			fmt.Printf("Would remove worktree: %s\n", w.name)
			handleBranchCleanup(w.branch, w.name, deleteBranch, deleteRemote, dryRun)
			continue
		}

		fmt.Fprintln(os.Stderr, "Removing worktree...")
		if err := wt.RemoveWorktree(w.path, true); err != nil {
			wt.Warn("failed to remove %s: %s", w.name, err)
			continue
		}
		fmt.Fprintf(os.Stderr, "Deleted worktree: %s%s%s\n", wt.ColorGreen, w.name, wt.ColorReset)
		handleBranchCleanup(w.branch, w.name, deleteBranch, deleteRemote, dryRun)
	}

	return nil
}

// handleDeleteStale selects every non-main worktree that is idle (filesystem
// mtime older than the resolved threshold) and routes the selection through the
// existing handleDeleteMultiple flow — so each removal still passes through the
// per-worktree stash/unpushed safety prompts and rollback. Idleness only
// pre-selects candidates; it is never the sole gate for removal (R20).
//
// staleValue is the raw flag value: "" / "7d" (bare --stale via NoOptDefVal) or
// an "Nd" override. An invalid value exits ExitInvalidArgs. Zero matches is not
// an error — it prints an informational message and exits ExitSuccess.
func handleDeleteStale(session *wt.MenuSession, staleValue string, nonInteractive bool, deleteBranch, deleteRemote, stashMode string, dryRun bool) error {
	threshold, err := wt.ParseIdleThreshold(staleValue)
	if err != nil {
		return wt.ReturnError(wt.ExitInvalidArgs,
			"Invalid --stale threshold",
			err.Error(),
			"Use a day-suffixed integer, e.g. --stale=30d")
	}

	ctx, err := wt.GetRepoContext()
	if err != nil {
		return wt.ReturnError(wt.ExitGeneralError, "Cannot get repo context", err.Error(), "")
	}

	entries, err := listWorktreeEntries()
	if err != nil {
		return wt.ReturnError(wt.ExitGitError, "Cannot list worktrees", err.Error(), "")
	}

	now := time.Now()
	var idleNames []string
	for _, e := range entries {
		if e.path == ctx.RepoRoot {
			continue // main worktree is never an idle candidate (R21)
		}
		if wt.IsIdle(wt.RecencyOf(e.path), now, threshold) {
			idleNames = append(idleNames, filepath.Base(e.path))
		}
	}

	if len(idleNames) == 0 {
		fmt.Fprintf(os.Stderr, "No idle worktrees (threshold: %s).\n", formatThreshold(threshold))
		return nil
	}

	return handleDeleteMultiple(session, idleNames, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun)
}

// formatThreshold renders a whole-day duration back as an Nd string for the
// informational empty-state message, matching the --stale=Nd input form. Uses
// integer duration division — thresholds are always whole-day durations, so no
// float conversion or truncation is needed.
func formatThreshold(d time.Duration) string {
	return fmt.Sprintf("%dd", d/(24*time.Hour))
}

func handleDeleteMenu(session *wt.MenuSession, nonInteractive bool, deleteBranch, deleteRemote, stashMode string, dryRun bool) error {
	ctx, err := wt.GetRepoContext()
	if err != nil {
		return wt.ReturnError(wt.ExitGeneralError, "Cannot get repo context", err.Error(), "")
	}

	entries, err := listWorktreeEntries()
	if err != nil {
		return wt.ReturnError(wt.ExitGitError, "Cannot list worktrees", err.Error(), "")
	}

	type wtOption struct {
		name   string
		path   string
		branch string
	}

	var options []wtOption

	for _, e := range entries {
		if e.path == ctx.RepoRoot {
			continue
		}
		name := filepath.Base(e.path)
		options = append(options, wtOption{name: name, path: e.path, branch: e.branch})
	}

	if len(options) == 0 {
		fmt.Fprintln(os.Stderr, "No worktrees found.")
		return nil
	}

	// Order newest-first via the shared recency comparator, matching the
	// wt open menu. The newest worktree lands first among worktrees and stays
	// the pre-selected default (offset by the prepended "All"/"All idle" entries).
	wt.SortByRecency(options,
		func(o wtOption) string { return o.path },
		func(o wtOption) string { return o.name },
	)

	// Determine idleness per option from the recency signal. This re-stats each
	// path once (SortByRecency does not expose its internal keys), which is
	// acceptable on the interactive menu path at the ≤100-worktree scale and keeps
	// the annotation consistent with --stale. Note R6's no-extra-stat guarantee
	// governs only the wt list path, not this menu. Idle options are annotated
	// with a trailing ", idle"; the count drives the optional "All idle (N)" entry.
	now := time.Now()
	idle := make([]bool, len(options))
	var idleNames []string
	for i, o := range options {
		if wt.IsIdle(wt.RecencyOf(o.path), now, wt.DefaultIdleThreshold) {
			idle[i] = true
			idleNames = append(idleNames, o.name)
		}
	}

	// Build the menu: "All (N worktrees)" at index 1, then "All idle (M)" at
	// index 2 ONLY when at least one worktree is idle (no "All idle (0)" row).
	// The first worktree row — and the pre-selected default — is index 2 when
	// "All idle" is absent, and shifts to 3 when it is present (amending the
	// recency-ordering contract's documented defaultIdx = 2).
	allLabel := fmt.Sprintf("All (%d worktrees)", len(options))
	menuNames := []string{allLabel}
	hasAllIdle := len(idleNames) > 0
	if hasAllIdle {
		menuNames = append(menuNames, fmt.Sprintf("All idle (%d)", len(idleNames)))
	}
	for i, o := range options {
		label := fmt.Sprintf("%s (%s)", o.name, o.branch)
		if idle[i] {
			label += ", idle"
		}
		menuNames = append(menuNames, label)
	}

	// firstWorktreeIdx is the menu index of the first (newest) worktree row.
	firstWorktreeIdx := 2
	if hasAllIdle {
		firstWorktreeIdx = 3
	}
	defaultIdx := firstWorktreeIdx

	choice, err := session.Show("Select worktree to delete:", menuNames, defaultIdx)
	if err != nil {
		return err
	}
	if choice == 0 {
		fmt.Fprintln(os.Stderr, "Cancelled.")
		return nil
	}

	if choice == 1 {
		return handleDeleteAll(session, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun)
	}

	if hasAllIdle && choice == 2 {
		// Route the idle subset through the existing multi-delete flow — no new
		// deletion code path; per-worktree safety prompts/rollback still run.
		return handleDeleteMultiple(session, idleNames, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun)
	}

	selected := options[choice-firstWorktreeIdx]
	rb := wt.NewRollback()
	return handleDeleteByName(session, selected.name, nonInteractive, deleteBranch, deleteRemote, stashMode, dryRun, rb)
}

func handleUncommittedChanges(session *wt.MenuSession, wtName, stashMode string, nonInteractive bool, dryRun bool, rb *wt.Rollback) error {
	dateStr := time.Now().Format("2006-01-02")

	// Under --dry-run, report what the equivalent consented run would do — the
	// hazard is detected with the same live functions, but no stash/discard is
	// performed and no prompt is shown.
	if dryRun {
		if stashMode == "stash" {
			fmt.Println("Would stash uncommitted changes")
		} else {
			fmt.Println("Would discard uncommitted changes (use --stash to preserve them)")
		}
		return nil
	}

	if stashMode == "stash" {
		fmt.Fprintln(os.Stderr, "Stashing changes...")
		hash, err := wt.StashCreate(fmt.Sprintf("wt-delete: saved from worktree '%s' on %s", wtName, dateStr))
		if err != nil {
			return err
		}
		if hash != "" {
			fmt.Fprintf(os.Stderr, "Changes stashed (hash: %s). Recover with 'git stash list' or 'git stash apply %s'\n", hash, hash)
		}
		return nil
	}

	if nonInteractive {
		fmt.Fprintln(os.Stderr, "Discarding uncommitted changes...")
		return nil
	}

	// Diagnostic → stderr (wt.Warn). The blank lines around it are menu-layout
	// framing the helper does not emit (Warn appends a single trailing newline).
	fmt.Fprintln(os.Stderr)
	wt.Warn("Worktree has uncommitted changes")
	fmt.Fprintln(os.Stderr)

	choice, err := session.Show("What would you like to do?", []string{
		"Stash changes and delete (Recommended)",
		"Discard changes and delete",
	}, 1)
	if err != nil {
		return err
	}

	switch choice {
	case 1:
		fmt.Fprintln(os.Stderr, "Stashing changes...")
		hash, err := wt.StashCreate(fmt.Sprintf("wt-delete: saved from worktree '%s' on %s", wtName, dateStr))
		if err != nil {
			return err
		}
		if hash != "" {
			fmt.Fprintf(os.Stderr, "Changes stashed (hash: %s). Recover with 'git stash list' or 'git stash apply %s'\n", hash, hash)
		}
	case 2:
		fmt.Fprintln(os.Stderr, "Discarding changes...")
	case 0:
		fmt.Fprintln(os.Stderr, "Cancelled.")
		return wt.NewExitError(wt.ExitSuccess)
	}
	return nil
}

func handleUnpushedCommits(session *wt.MenuSession, branch string, nonInteractive bool, dryRun bool) error {
	// Under --dry-run, report what a consented run would lose (same live
	// GetUnpushedCount detection), then return — no prompt, no branch mutation.
	// The report fires regardless of --non-interactive: a preview's value is
	// the information it surfaces.
	if dryRun {
		count := wt.GetUnpushedCount(branch)
		fmt.Printf("Would lose %d unpushed commit(s) on branch %s\n", count, branch)
		return nil
	}

	if nonInteractive {
		return nil
	}

	count := wt.GetUnpushedCount(branch)
	// Diagnostic → stderr (wt.Warn). The blank lines around it are menu-layout
	// framing the helper does not emit (Warn appends a single trailing newline).
	fmt.Fprintln(os.Stderr)
	wt.Warn("Branch has %d unpushed commit(s)", count)
	fmt.Fprintln(os.Stderr)

	fmt.Fprintln(os.Stderr, "Commits that will be lost:")
	lines := wt.GetUnpushedCommitLines(branch, 5)
	for _, line := range lines {
		fmt.Fprintf(os.Stderr, "  %s\n", line)
	}
	if count > 5 {
		fmt.Fprintf(os.Stderr, "  ... and %d more\n", count-5)
	}
	fmt.Fprintln(os.Stderr)

	choice, err := session.Show("Continue anyway?", []string{
		"Yes, delete (commits will be lost)",
	}, 0)
	if err != nil {
		return err
	}
	if choice == 0 {
		fmt.Fprintln(os.Stderr, "Cancelled.")
		return wt.NewExitError(wt.ExitSuccess)
	}
	return nil
}

func handleBranchCleanup(branch, wtName, deleteBranch, deleteRemote string, dryRun bool) {
	// A detached worktree (e.g. a `wt create --temp` one) has no branch: no
	// cleanup, no orphan wt/ cleanup, --branch true is a no-op.
	if branch == "" || wt.IsDetachedBranch(branch) {
		return
	}

	// Tri-state logic for deleteBranch:
	//   ""      = auto mode: delete only if branch == wtName
	//   "true"  = force delete regardless of name match
	//   "false" = skip deletion
	shouldDelete := false
	switch deleteBranch {
	case "true":
		shouldDelete = true
	case "false":
		shouldDelete = false
	default: // "" = auto mode
		if branch == wtName {
			shouldDelete = true
		} else {
			fmt.Fprintf(os.Stderr, "Skipped branch deletion: branch '%s' does not match worktree name '%s'; use --branch=true to force\n", branch, wtName)
		}
	}

	if shouldDelete {
		// The tri-state decision and remote-existence check above run live in
		// both modes; only the DeleteLocalBranch/DeleteRemoteBranch mutations are
		// gated, replaced by a "Would delete branch" preview line under --dry-run.
		if dryRun {
			fmt.Printf("Would delete branch: %s (local)\n", branch)
			if deleteRemote == "true" && wt.BranchExistsRemotely(branch) {
				fmt.Printf("Would delete branch: %s (remote)\n", branch)
			}
		} else {
			if err := wt.DeleteLocalBranch(branch, true); err == nil {
				fmt.Fprintf(os.Stderr, "Deleted branch: %s (local)\n", branch)
			}

			if deleteRemote == "true" && wt.BranchExistsRemotely(branch) {
				if err := wt.DeleteRemoteBranch(branch); err == nil {
					fmt.Fprintf(os.Stderr, "Deleted branch: %s (remote)\n", branch)
				} else {
					fmt.Fprintf(os.Stderr, "%sNote:%s Could not delete remote branch\n", wt.ColorYellow, wt.ColorReset)
				}
			}
		}
	}

	// Clean up orphaned wt/ branch (always runs regardless of deleteBranch). The
	// live path deletes the local orphan (DeleteLocalBranch no-ops when absent)
	// and, independently of local existence, the remote orphan when it exists on
	// origin. Under --dry-run the local and remote previews are gated separately
	// to mirror that structure exactly (both BranchExistsLocally and
	// BranchExistsRemotely are read-only): the local "Would …" line prints only
	// when the orphan exists locally, and the remote line prints whenever the
	// remote orphan exists — including the remote-only case where no local orphan
	// is present.
	wtOriginBranch := "wt/" + wtName
	if wtOriginBranch != branch {
		if dryRun {
			if wt.BranchExistsLocally(wtOriginBranch) {
				fmt.Printf("Would delete branch: %s (local)\n", wtOriginBranch)
			}
			if deleteRemote == "true" && wt.BranchExistsRemotely(wtOriginBranch) {
				fmt.Printf("Would delete branch: %s (remote)\n", wtOriginBranch)
			}
		} else {
			if err := wt.DeleteLocalBranch(wtOriginBranch, true); err == nil {
				fmt.Fprintf(os.Stderr, "Deleted branch: %s (local)\n", wtOriginBranch)
			}
			if deleteRemote == "true" && wt.BranchExistsRemotely(wtOriginBranch) {
				if err := wt.DeleteRemoteBranch(wtOriginBranch); err == nil {
					fmt.Fprintf(os.Stderr, "Deleted branch: %s (remote)\n", wtOriginBranch)
				}
			}
		}
	}
}

// worktreeIsDirty reports whether the worktree at wtPath has uncommitted
// tracked changes (working-tree or staged) or untracked files. It probes the
// target path directly (cmd.Dir = wtPath) rather than the process CWD, so it
// works for the ByName/Multiple/All paths that target arbitrary worktrees —
// unlike the CWD-scoped wt.HasUncommittedChanges/HasUntrackedFiles used by the
// current-worktree path. All three probes are read-only and safe under dry-run.
func worktreeIsDirty(wtPath string) bool {
	cmd := exec.Command("git", "diff", "--quiet", "HEAD")
	cmd.Dir = wtPath
	if cmd.Run() != nil {
		return true
	}

	cmd = exec.Command("git", "diff", "--cached", "--quiet", "HEAD")
	cmd.Dir = wtPath
	if cmd.Run() != nil {
		return true
	}

	cmd = exec.Command("git", "ls-files", "--others", "--exclude-standard")
	cmd.Dir = wtPath
	out, err := cmd.Output()
	if err == nil && strings.TrimSpace(string(out)) != "" {
		return true
	}

	return false
}

func handleStashInDir(wtPath, name string, dryRun bool) {
	// Check if there are changes to stash. worktreeIsDirty's probes are
	// read-only and run live in both modes; only the stash mutation below is gated.
	if !worktreeIsDirty(wtPath) {
		return
	}

	if dryRun {
		fmt.Println("Would stash uncommitted changes")
		return
	}

	fmt.Fprintln(os.Stderr, "Stashing changes...")
	dateStr := time.Now().Format("2006-01-02")
	msg := fmt.Sprintf("wt-delete: saved from worktree '%s' on %s", name, dateStr)

	// Run stash in the worktree directory
	addCmd := exec.Command("git", "add", "-A")
	addCmd.Dir = wtPath
	addCmd.Run()

	createCmd := exec.Command("git", "stash", "create", msg)
	createCmd.Dir = wtPath
	out, err := createCmd.Output()
	if err != nil {
		return
	}

	hash := strings.TrimSpace(string(out))
	if hash == "" {
		return
	}

	storeCmd := exec.Command("git", "stash", "store", hash, "-m", msg)
	storeCmd.Dir = wtPath
	storeCmd.Run()

	resetCmd := exec.Command("git", "reset", "--hard", "HEAD")
	resetCmd.Dir = wtPath
	resetCmd.Run()

	cleanCmd := exec.Command("git", "clean", "-fd")
	cleanCmd.Dir = wtPath
	cleanCmd.Run()

	fmt.Fprintf(os.Stderr, "Changes stashed (hash: %s). Recover with 'git stash list' or 'git stash apply %s'\n", hash, hash)
}
