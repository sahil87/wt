package worktree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"
)

// Exit codes matching the bash wt scripts.
const (
	ExitSuccess         = 0
	ExitGeneralError    = 1
	ExitInvalidArgs     = 2
	ExitGitError        = 3
	ExitRetryExhausted  = 4
	ExitByobuTabError   = 5
	ExitTmuxWindowError = 6
	ExitInitFailed      = 7
)

// ANSI color codes, disabled when NO_COLOR is set.
var (
	ColorRed    = "\033[0;31m"
	ColorYellow = "\033[0;33m"
	ColorGreen  = "\033[0;32m"
	ColorBold   = "\033[1m"
	ColorReset  = "\033[0m"
)

func init() {
	if os.Getenv("NO_COLOR") != "" {
		ColorRed = ""
		ColorYellow = ""
		ColorGreen = ""
		ColorBold = ""
		ColorReset = ""
	}
}

// phaseSeparatorWidth is the fixed total visible width (label + glyphs +
// spaces) of a phase separator line. The separator does NOT query the
// terminal size — a fixed width keeps output deterministic for tests and is
// consistent with the single-binary / no-hidden-state posture.
const phaseSeparatorWidth = 40

// PhaseSeparator returns a labeled rule line for stderr (no trailing newline —
// callers add it via the Fprintln they already use). It frames a bold label
// with a fixed-width rule so phase boundaries (Git, Init, Open) are
// attributable in captured logs.
//
// Layout: two leading glyphs, a space, the label, a space, then enough
// trailing glyphs to fill phaseSeparatorWidth VISIBLE columns (ANSI escapes
// around the label are not counted). When color is enabled the rule uses the
// unicode box-drawing glyph and the label is wrapped in ColorBold:
//
//	── Git ──────────────────────────────
//
// When NO_COLOR is set, the package init() blanks ColorBold/ColorReset; the
// separator detects that (via the blanked vars, not a fresh os.Getenv) and
// emits a plain-ASCII rule with no ANSI escapes:
//
//	-- Git ------------------------------
func PhaseSeparator(label string) string {
	colorEnabled := ColorReset != ""

	glyph := "-"
	if colorEnabled {
		glyph = "─" // ─ U+2500 BOX DRAWINGS LIGHT HORIZONTAL
	}

	const leading = 2
	// Visible width = leading glyphs + space + label + space + trailing glyphs.
	// Count the label in runes (visible columns), not bytes, so a label with
	// multi-byte runes (e.g. a non-ASCII WORKTREE_INIT_SCRIPT path) still
	// renders at the fixed visible width.
	trailing := phaseSeparatorWidth - leading - 1 - utf8.RuneCountInString(label) - 1
	if trailing < 0 {
		trailing = 0
	}

	renderedLabel := label
	if colorEnabled {
		renderedLabel = ColorBold + label + ColorReset
	}

	return fmt.Sprintf("%s %s %s",
		strings.Repeat(glyph, leading),
		renderedLabel,
		strings.Repeat(glyph, trailing))
}

// WtError formats a structured error message and writes it to stderr.
// Format: "Error: {what}\n  Why: {why}\n  Fix: {fix}"
func WtError(what, why, fix string) string {
	msg := fmt.Sprintf("%sError:%s %s\n  %sWhy:%s %s",
		ColorRed, ColorReset, what,
		ColorBold, ColorReset, why)
	if fix != "" {
		msg += fmt.Sprintf("\n  %sFix:%s %s", ColorBold, ColorReset, fix)
	}
	return msg
}

// PrintError writes a structured error to stderr.
func PrintError(what, why, fix string) {
	fmt.Fprintln(os.Stderr, WtError(what, why, fix))
}

// Warn writes a color-wrapped "Warning:" diagnostic to stderr. It is the single
// helper for one-line "Warning:" diagnostics in the CLI: the create/delete
// warning call sites route through it so the prefix, stream (stderr), and color
// are consistent. (The verbose init not-found warning, InitNotFound.RenderWarning
// in init.go, is the one exception — it builds its own multi-line "Warning:" text
// and does not route through this helper.) Respects the NO_COLOR-blanked package
// color vars (no fresh os.Getenv).
func Warn(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "%sWarning:%s %s\n", ColorYellow, ColorReset, fmt.Sprintf(format, args...))
}

// ExitCodeError carries a typed CLI exit code returned from a Cobra RunE.
// When Silent is true, the subcommand has already written its structured
// diagnostic (e.g. via PrintError or PrintInitFailureBanner) to stderr and
// the root handler MUST NOT print a duplicate error line.
type ExitCodeError struct {
	Code   int
	Err    error
	Silent bool
}

func (e *ExitCodeError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

func (e *ExitCodeError) Unwrap() error { return e.Err }

// NewExitError returns a silent ExitCodeError carrying the given typed exit code.
func NewExitError(code int) error {
	return &ExitCodeError{Code: code, Silent: true}
}

// ReturnError prints a structured WtError to stderr and returns a silent
// ExitCodeError with code. Subcommand RunE handlers use this instead of
// ExitWithError so the process is not terminated directly (allowing in-process
// callers such as `wt serve --stdio` to capture the exit code cleanly).
func ReturnError(code int, what, why, fix string) error {
	PrintError(what, why, fix)
	return &ExitCodeError{Code: code, Silent: true}
}

// ExitWithError prints a structured error and exits with the given code.
func ExitWithError(code int, what, why, fix string) {
	PrintError(what, why, fix)
	Exit(code)
}

// beforeExit runs before Exit ends the process. main sets it once, before any
// command runs.
var beforeExit func()

// BeforeExit registers fn to run before Exit ends the process, replacing any
// earlier registration. os.Exit skips deferred functions, so work that must
// finish before the process ends is registered here instead of deferred.
func BeforeExit(fn func()) {
	beforeExit = fn
}

// Exit runs the function registered with BeforeExit, then ends the process
// with code. Every exit a command takes on its own goroutine goes through it —
// never a bare os.Exit — so the registered function runs on each of them.
func Exit(code int) {
	if beforeExit != nil {
		beforeExit()
	}
	os.Exit(code)
}

// ExitNow ends the process with code at once, without running the function
// registered with BeforeExit. It is for an exit taken on another goroutine
// while the command is still running — the SIGINT/SIGTERM handlers — where
// any wait would let the command go on changing things after the interrupt.
func ExitNow(code int) {
	os.Exit(code)
}

// Banner labels for PrintInitFailureBanner. Named so the canonical wording
// lives in one place and tests can assert against shape, not byte equality.
const (
	bannerLabelWorktree = "Worktree:"
	bannerLabelGo       = "Go:      "
	bannerLabelRetry    = "Retry:   "
	bannerLabelRemove   = "Remove:  "
	bannerKeptNote      = "(kept — git operations succeeded)"
	bannerOutputNote    = "(init output is above)"
)

// InitFailureMessage is the banner's status phrasing ("init script exited with
// status N", or "init script did not complete" when err does not unwrap to an
// *exec.ExitError). It is also the `error.message` of the `wt create --json`
// init-failure document, so the copy has a single source.
func InitFailureMessage(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fmt.Sprintf("init script exited with status %d", exitErr.ExitCode())
	}
	return "init script did not complete"
}

// PrintInitFailureBanner writes a structured init-failure banner to stderr.
// The banner reports the failure shape (status code when err unwraps to
// *exec.ExitError, otherwise a generic phrasing), the absolute worktree path
// that was kept, a copy-paste-ready retry command, and a remove hint.
//
// Banner order (name/path values are single-quoted for copy/paste safety —
// see shellQuoteSingle and the assertions in errors_test.go):
//  1. Status line ("init script exited with status N" / "did not complete")
//     + reminder that the init output streamed above.
//  2. Worktree: <absolute path>  (kept — git operations succeeded)
//  3. Go:       wt go '<name>'
//  4. Retry:    cd '<wtPath>' && wt init
//  5. Remove:   wt delete '<name>'
//
// The Go/Retry/Remove hints are grouped after Worktree as the action hints.
// The Go hint points at the selection-free navigation command for the kept
// worktree; it lives in this shared helper so EVERY caller path (interactive
// yes/no AND non-interactive) gains the same discoverability.
//
// `&&` (never `;`) is used in the retry hint so it parses identically in
// bash, zsh, and fish.
func PrintInitFailureBanner(wtPath, name string, err error) {
	statusLine := fmt.Sprintf("%sError:%s %s %s",
		ColorRed, ColorReset, InitFailureMessage(err), bannerOutputNote)

	fmt.Fprintln(os.Stderr, statusLine)
	fmt.Fprintf(os.Stderr, "  %s%s%s %s  %s\n",
		ColorBold, bannerLabelWorktree, ColorReset, wtPath, bannerKeptNote)
	// Single-quote path and name so the hints stay correct when they contain
	// spaces or shell metacharacters (e.g. macOS dirs with spaces).
	fmt.Fprintf(os.Stderr, "  %s%s%s wt go '%s'\n",
		ColorBold, bannerLabelGo, ColorReset, shellQuoteSingle(name))
	fmt.Fprintf(os.Stderr, "  %s%s%s cd '%s' && wt init\n",
		ColorBold, bannerLabelRetry, ColorReset, shellQuoteSingle(wtPath))
	fmt.Fprintf(os.Stderr, "  %s%s%s wt delete '%s'\n",
		ColorBold, bannerLabelRemove, ColorReset, shellQuoteSingle(name))
}
