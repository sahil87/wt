package main

import (
	"github.com/sahil87/shll/src/telemetry"

	wt "github.com/sahil87/wt/internal/worktree"
)

// pingTool is the name wt reports under in the toolkit's usage ping.
const pingTool = "wt"

// The invocation notUse recognises: `wt open` with the two flags that together
// select its machine registry.
const (
	openVerb      = "open"
	listFlag      = "--list"
	jsonFlag      = "--json"
	endOfFlagsArg = "--"
)

// withPing runs the invocation between the two calls of the toolkit's usage
// telemetry (github.com/sahil87/shll/src/telemetry) and returns run's exit
// code.
//
// wt makes no network request. Start records the use in a local file under
// the toolkit's state directory and starts `shll telemetry flush` as a
// detached background process, which sends the ping; without shll on PATH (or
// a running HexoKit daemon) the use is recorded and never sent. The library
// owns every rule: at most one use per UTC day, and nothing from a
// development build, under CI, with DO_NOT_TRACK set, or after `shll
// telemetry disable`. It never fails and prints nothing but its one-time
// notice, so wt behaves the same whether or not a use was recorded or sent.
//
// Wait has nothing to wait for in a real run, because the upload happens in
// that other process. It holds the process (at most 300 ms) only under
// telemetrytest, where the upload runs inside the test's own process. It is
// registered with wt.BeforeExit as well as called here, because most failure
// paths leave through wt.Exit and never return to this function. The one exit
// that skips it is an interrupt (wt.ExitNow in the SIGINT/SIGTERM handlers):
// the command is still running on the main goroutine then, and must stop at
// once.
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
// about itself or starting an internal worker, beyond the invocations the
// library already skips (telemetry.Housekeeping: shell-init, completion,
// help-dump, update, skill, --help, --version, and a leading -v). Everything
// else counts, including the calls other tools make to get real work done:
// hop's `wt open <path>` and `wt list --json`, fab's and HexoKit's `wt create`.
//
// wt's two rules of its own:
//  1. `wt open --list --json` is the app registry HexoKit's server reads to
//     fill its own "open in" menu (launcher contract §2, the query form). The
//     human `wt open --list` table counts. The match is on the documented
//     spelling only; any other spelling of the flags counts as use.
//  2. `wt serve` (hidden internal NDJSON stdio worker) is daemon plumbing
//     spawned by HexoKit (including to query `open --list --json`).
func notUse(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if args[0] == serveVerb {
		return true
	}
	if args[0] != openVerb {
		return false
	}
	return hasFlag(args[1:], listFlag) && hasFlag(args[1:], jsonFlag)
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
