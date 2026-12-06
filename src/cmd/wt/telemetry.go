package main

import (
	"github.com/sahil87/shll/src/telemetry"

	wt "github.com/sahil87/wt/internal/worktree"
)

// pingTool is the name wt reports under in the toolkit's usage ping.
const pingTool = "wt"

// Invocations notUse recognises: the subcommand names, the two flags that
// together select `wt open`'s machine registry, and the root's version
// shorthand.
const (
	skillVerb        = "skill"
	openVerb         = "open"
	listFlag         = "--list"
	jsonFlag         = "--json"
	endOfFlagsArg    = "--"
	versionShorthand = "-v"
)

// withPing runs the invocation between the two halves of the toolkit's usage
// ping (github.com/sahil87/shll/src/telemetry) and returns run's exit code.
//
// The sender owns every rule: at most one ping per UTC day, and nothing from
// a development build, under CI, with DO_NOT_TRACK set, or after `shll
// telemetry disable`. It never fails and prints nothing but its one-time
// notice, so wt behaves the same whether or not a ping went out.
//
// Wait holds the process at most 300 ms for a ping still in flight. It is
// registered with wt.BeforeExit as well as called here, because most failure
// paths leave through wt.Exit and never return to this function. The one exit
// that does not wait is an interrupt (wt.ExitNow in the SIGINT/SIGTERM
// handlers): the command is still running on the main goroutine then, and
// must stop at once.
//
// Per Constitution V this stays in cmd/: it is process wiring around os.Args
// and the exit, with no worktree logic to push into internal/worktree.
func withPing(version string, args []string, run func() int) int {
	var ping *telemetry.Run // Wait is safe on a nil *Run
	if !notUse(args) {
		ping = telemetry.Start(pingTool, version, args)
	}
	wt.BeforeExit(ping.Wait)
	code := run()
	ping.Wait()
	return code
}

// notUse reports whether args (os.Args[1:]) is another program asking wt
// about itself, beyond the invocations the sender already skips
// (telemetry.Housekeeping: shell-init, completion, help-dump, update, --help,
// --version). Everything else counts, including the calls other tools make to
// get real work done: hop's `wt open <path>` and `wt list --json`, fab's and
// HexoKit's `wt create`.
//
//   - `wt skill` is the static agent briefing, read through `shll skill wt`.
//     Skipping it also keeps the skill standard's "stderr is empty on success"
//     true on the one run that would print the sender's notice.
//   - `wt open --list --json` is the app registry HexoKit's server reads to
//     fill its own "open in" menu (launcher contract §2, the query form). The
//     human `wt open --list` table counts. The match is on the documented
//     spelling only; any other spelling of the flags counts as use.
//   - `wt -v` is cobra's shorthand for the root's `--version`, the same
//     version probe under a spelling the sender's list does not carry.
func notUse(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case skillVerb, versionShorthand:
		return true
	case openVerb:
		return hasFlag(args[1:], listFlag) && hasFlag(args[1:], jsonFlag)
	}
	return false
}

// hasFlag reports whether flag appears in args before the end-of-flags "--".
func hasFlag(args []string, flag string) bool {
	for _, arg := range args {
		if arg == endOfFlagsArg {
			return false
		}
		if arg == flag {
			return true
		}
	}
	return false
}
