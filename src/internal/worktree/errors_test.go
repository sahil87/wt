package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

// captureStderr swaps os.Stderr for a pipe, runs fn, and returns whatever
// was written. Used so PrintInitFailureBanner can be asserted without
// touching the real terminal.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stderr = w

	var buf bytes.Buffer
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&buf, r)
		close(done)
	}()

	defer func() {
		os.Stderr = orig
	}()
	fn()
	w.Close()
	<-done
	wg.Wait()
	return buf.String()
}

// makeExitError runs a tiny `false`-equivalent so we get a real
// *exec.ExitError with a known status. Avoids reaching into unexported
// fields of exec.ExitError. Skips the calling test when no POSIX shell
// is on PATH (Windows, minimal containers) — the seam being tested
// (banner shape) is OS-agnostic; only the fixture needs sh.
func makeExitError(t *testing.T, status int) error {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skipf("sh not on PATH; cannot construct *exec.ExitError fixture: %v", err)
	}
	cmd := exec.Command("sh", "-c", fmt.Sprintf("exit %d", status))
	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected sh -c 'exit %d' to fail", status)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("expected *exec.ExitError, got %T", err)
	}
	return err
}

func TestWtError_Format(t *testing.T) {
	// Save original colors
	origRed := ColorRed
	origBold := ColorBold
	origReset := ColorReset
	defer func() {
		ColorRed = origRed
		ColorBold = origBold
		ColorReset = origReset
	}()

	// Disable colors for testing
	ColorRed = ""
	ColorBold = ""
	ColorReset = ""

	msg := WtError("Something failed", "Because of X", "Do Y instead")

	if !strings.Contains(msg, "Error: Something failed") {
		t.Errorf("error message should contain 'Error: Something failed', got: %s", msg)
	}
	if !strings.Contains(msg, "Why: Because of X") {
		t.Errorf("error message should contain 'Why: Because of X', got: %s", msg)
	}
	if !strings.Contains(msg, "Fix: Do Y instead") {
		t.Errorf("error message should contain 'Fix: Do Y instead', got: %s", msg)
	}
}

func TestWtError_WithoutFix(t *testing.T) {
	origRed := ColorRed
	origBold := ColorBold
	origReset := ColorReset
	defer func() {
		ColorRed = origRed
		ColorBold = origBold
		ColorReset = origReset
	}()

	ColorRed = ""
	ColorBold = ""
	ColorReset = ""

	msg := WtError("Something failed", "Because of X", "")

	if strings.Contains(msg, "Fix:") {
		t.Errorf("error message should not contain 'Fix:' when fix is empty, got: %s", msg)
	}
}

func TestWtError_NoColor(t *testing.T) {
	// Set NO_COLOR and manually apply
	origRed := ColorRed
	origBold := ColorBold
	origReset := ColorReset
	defer func() {
		ColorRed = origRed
		ColorBold = origBold
		ColorReset = origReset
	}()

	ColorRed = ""
	ColorBold = ""
	ColorReset = ""

	msg := WtError("Test", "Why", "Fix")

	// Should not contain ANSI codes
	if strings.Contains(msg, "\033[") {
		t.Errorf("NO_COLOR: message should not contain ANSI codes, got: %s", msg)
	}
}

func TestWtError_WithColor(t *testing.T) {
	origRed := ColorRed
	origBold := ColorBold
	origReset := ColorReset
	defer func() {
		ColorRed = origRed
		ColorBold = origBold
		ColorReset = origReset
	}()

	ColorRed = "\033[0;31m"
	ColorBold = "\033[1m"
	ColorReset = "\033[0m"

	msg := WtError("Test", "Why", "Fix")

	if !strings.Contains(msg, "\033[0;31m") {
		t.Errorf("color: message should contain ANSI red code, got: %s", msg)
	}
	if !strings.Contains(msg, "\033[1m") {
		t.Errorf("color: message should contain ANSI bold code, got: %s", msg)
	}
}

func TestWarn_WithColor(t *testing.T) {
	origYellow, origReset := ColorYellow, ColorReset
	defer func() { ColorYellow, ColorReset = origYellow, origReset }()
	ColorYellow, ColorReset = "\033[0;33m", "\033[0m"

	out := captureStderr(t, func() {
		Warn("uncommitted changes in %s", "repo")
	})

	if !strings.Contains(out, "\033[0;33mWarning:\033[0m uncommitted changes in repo") {
		t.Errorf("Warn should color-wrap the Warning: prefix and format args, got: %q", out)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Errorf("Warn must append a single trailing newline, got: %q", out)
	}
}

func TestWarn_NoColor(t *testing.T) {
	// NO_COLOR state: package init() blanks the color vars. Replicate via the
	// same save/blank/restore pattern the other tests use.
	origYellow, origReset := ColorYellow, ColorReset
	defer func() { ColorYellow, ColorReset = origYellow, origReset }()
	ColorYellow, ColorReset = "", ""

	out := captureStderr(t, func() {
		Warn("plain %d", 7)
	})

	if out != "Warning: plain 7\n" {
		t.Errorf("NO_COLOR Warn should be plain %q, got: %q", "Warning: plain 7\n", out)
	}
	if strings.Contains(out, "\033[") {
		t.Errorf("NO_COLOR Warn must contain no ANSI escapes, got: %q", out)
	}
}

func TestPrintInitFailureBanner_ExitError(t *testing.T) {
	origRed, origBold, origReset := ColorRed, ColorBold, ColorReset
	defer func() { ColorRed, ColorBold, ColorReset = origRed, origBold, origReset }()
	ColorRed, ColorBold, ColorReset = "", "", ""

	wtPath := "/tmp/test-worktree-abc"
	name := "abc"
	err := makeExitError(t, 2)

	out := captureStderr(t, func() {
		PrintInitFailureBanner(wtPath, name, err)
	})

	if !strings.Contains(out, wtPath) {
		t.Errorf("banner missing worktree path %q:\n%s", wtPath, out)
	}
	if !strings.Contains(out, "status 2") {
		t.Errorf("banner missing 'status 2' for *exec.ExitError:\n%s", out)
	}
	if !strings.Contains(out, "wt go '"+name+"'") {
		t.Errorf("banner missing 'wt go %s' navigation hint (single-quoted):\n%s", name, out)
	}
	if !strings.Contains(out, "wt init") {
		t.Errorf("banner missing 'wt init' retry hint:\n%s", out)
	}
	if !strings.Contains(out, "&&") {
		t.Errorf("banner missing '&&' in retry hint (must be copy-paste safe across shells):\n%s", out)
	}
	if !strings.Contains(out, "wt delete '"+name+"'") {
		t.Errorf("banner missing 'wt delete %s' remove hint (single-quoted):\n%s", name, out)
	}
}

func TestPrintInitFailureBanner_NonExitError(t *testing.T) {
	origRed, origBold, origReset := ColorRed, ColorBold, ColorReset
	defer func() { ColorRed, ColorBold, ColorReset = origRed, origBold, origReset }()
	ColorRed, ColorBold, ColorReset = "", "", ""

	wtPath := "/tmp/test-worktree-xyz"
	name := "xyz"
	// Plain error that does NOT unwrap to *exec.ExitError.
	err := errors.New("init process killed before exit")

	out := captureStderr(t, func() {
		PrintInitFailureBanner(wtPath, name, err)
	})

	if strings.Contains(out, "status ") {
		t.Errorf("non-ExitError banner should NOT contain 'status N':\n%s", out)
	}
	if !strings.Contains(out, wtPath) {
		t.Errorf("banner missing worktree path %q:\n%s", wtPath, out)
	}
	if !strings.Contains(out, "wt go '"+name+"'") {
		t.Errorf("banner missing 'wt go %s' navigation hint (single-quoted):\n%s", name, out)
	}
	if !strings.Contains(out, "wt init") {
		t.Errorf("banner missing 'wt init' retry hint:\n%s", out)
	}
	if !strings.Contains(out, "&&") {
		t.Errorf("banner missing '&&' in retry hint:\n%s", out)
	}
	if !strings.Contains(out, "wt delete '"+name+"'") {
		t.Errorf("banner missing 'wt delete %s' remove hint (single-quoted):\n%s", name, out)
	}
}

// TestPrintInitFailureBanner_PathWithSpaces verifies the retry/remove hints
// stay copy-paste-safe when the worktree path or name contains shell-special
// characters (spaces, single quotes). Regression: pre-fix the hint
// `cd /tmp/my repo/wt && wt init` would shell-split into `cd /tmp/my`.
func TestPrintInitFailureBanner_PathWithSpaces(t *testing.T) {
	origRed, origBold, origReset := ColorRed, ColorBold, ColorReset
	defer func() { ColorRed, ColorBold, ColorReset = origRed, origBold, origReset }()
	ColorRed, ColorBold, ColorReset = "", "", ""

	wtPath := "/tmp/my repo/wt with spaces"
	name := "my'name"
	err := errors.New("init failed")

	out := captureStderr(t, func() {
		PrintInitFailureBanner(wtPath, name, err)
	})

	// The path is wrapped in single quotes so the shell treats it as one token.
	if !strings.Contains(out, "cd '/tmp/my repo/wt with spaces' && wt init") {
		t.Errorf("retry hint must single-quote a spaces-containing path:\n%s", out)
	}
	// The name contains a single quote; shellQuoteSingle escapes it as '\''.
	if !strings.Contains(out, `wt delete 'my'\''name'`) {
		t.Errorf("remove hint must escape embedded single quotes in name:\n%s", out)
	}
	// The Go: navigation hint single-quotes the name the same way.
	if !strings.Contains(out, `wt go 'my'\''name'`) {
		t.Errorf("go hint must escape embedded single quotes in name:\n%s", out)
	}
}

// stripANSI removes CSI escape sequences (ESC [ ... letter) so the visible
// width of a colored separator can be measured. Counts runes, not bytes, so
// the multi-byte unicode rule glyph (─) is counted as one column.
func stripANSI(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\033' && i+1 < len(runes) && runes[i+1] == '[' {
			i += 2
			for i < len(runes) && (runes[i] < '@' || runes[i] > '~') {
				i++
			}
			// i now points at the final byte of the sequence (e.g. 'm'); the
			// loop's i++ skips it.
			continue
		}
		b.WriteRune(runes[i])
	}
	return b.String()
}

func TestPhaseSeparator_ColoredForm(t *testing.T) {
	origBold, origReset := ColorBold, ColorReset
	defer func() { ColorBold, ColorReset = origBold, origReset }()
	ColorBold = "\033[1m"
	ColorReset = "\033[0m"

	sep := PhaseSeparator("Git")

	if !strings.Contains(sep, "Git") {
		t.Errorf("colored separator missing label %q: %q", "Git", sep)
	}
	if !strings.Contains(sep, "─") {
		t.Errorf("colored separator missing unicode rule glyph %q: %q", "─", sep)
	}
	if !strings.Contains(sep, "\033[1m") {
		t.Errorf("colored separator missing ColorBold ANSI escape around label: %q", sep)
	}
}

func TestPhaseSeparator_NoColorForm(t *testing.T) {
	// Replicate the NO_COLOR state the package init() would produce by
	// blanking the color vars (the same save/blank/restore pattern the other
	// tests in this file use); avoids depending on process-start env.
	origBold, origReset := ColorBold, ColorReset
	defer func() { ColorBold, ColorReset = origBold, origReset }()
	ColorBold = ""
	ColorReset = ""

	sep := PhaseSeparator("Git")

	if !strings.Contains(sep, "Git") {
		t.Errorf("NO_COLOR separator missing label %q: %q", "Git", sep)
	}
	if !strings.Contains(sep, "-") {
		t.Errorf("NO_COLOR separator missing ASCII rule glyph %q: %q", "-", sep)
	}
	if strings.Contains(sep, "\033[") {
		t.Errorf("NO_COLOR separator must contain no ANSI escapes: %q", sep)
	}
	if strings.Contains(sep, "─") {
		t.Errorf("NO_COLOR separator must not use the unicode rule glyph: %q", sep)
	}
}

func TestPhaseSeparator_FixedWidthNoTrailingNewline(t *testing.T) {
	cases := []struct {
		name    string
		colored bool
		bold    string
		reset   string
		label   string
	}{
		{name: "colored", colored: true, bold: "\033[1m", reset: "\033[0m", label: "Init (fab sync)"},
		{name: "nocolor", colored: false, bold: "", reset: "", label: "Git"},
		// Multi-byte label: a non-ASCII WORKTREE_INIT_SCRIPT path. Width is
		// measured in visible columns (runes), so the separator must still be
		// exactly phaseSeparatorWidth wide even though the label is wider in
		// bytes than in runes. Regression guard for the len()-vs-RuneCount fix.
		{name: "multibyte", colored: false, bold: "", reset: "", label: "Init (café/iniciá.sh)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			origBold, origReset := ColorBold, ColorReset
			defer func() { ColorBold, ColorReset = origBold, origReset }()
			ColorBold, ColorReset = tc.bold, tc.reset

			sep := PhaseSeparator(tc.label)

			if strings.HasSuffix(sep, "\n") {
				t.Errorf("separator must not have a trailing newline: %q", sep)
			}

			visible := stripANSI(sep)
			if got := len([]rune(visible)); got != phaseSeparatorWidth {
				t.Errorf("visible width = %d, want %d (visible=%q)", got, phaseSeparatorWidth, visible)
			}
			if !strings.Contains(visible, tc.label) {
				t.Errorf("visible separator missing label %q: %q", tc.label, visible)
			}
		})
	}
}

func TestExitCodes(t *testing.T) {
	if ExitSuccess != 0 {
		t.Errorf("ExitSuccess = %d, want 0", ExitSuccess)
	}
	if ExitGeneralError != 1 {
		t.Errorf("ExitGeneralError = %d, want 1", ExitGeneralError)
	}
	if ExitInvalidArgs != 2 {
		t.Errorf("ExitInvalidArgs = %d, want 2", ExitInvalidArgs)
	}
	if ExitGitError != 3 {
		t.Errorf("ExitGitError = %d, want 3", ExitGitError)
	}
	if ExitRetryExhausted != 4 {
		t.Errorf("ExitRetryExhausted = %d, want 4", ExitRetryExhausted)
	}
	if ExitByobuTabError != 5 {
		t.Errorf("ExitByobuTabError = %d, want 5", ExitByobuTabError)
	}
	if ExitTmuxWindowError != 6 {
		t.Errorf("ExitTmuxWindowError = %d, want 6", ExitTmuxWindowError)
	}
	if ExitInitFailed != 7 {
		t.Errorf("ExitInitFailed = %d, want 7", ExitInitFailed)
	}
}

// exitChildEnv makes TestExit_BeforeExitHook the child process; its value
// names the exit function the child calls.
const exitChildEnv = "WT_TEST_EXIT_CHILD"

// exitHookMarker is what the child's BeforeExit function prints.
const exitHookMarker = "before-exit ran"

// TestExit_BeforeExitHook pins the two exit functions against a real process
// exit, which is the only way to observe them: Exit runs the registered
// function and then exits with the code; ExitNow exits with the code without
// running it.
func TestExit_BeforeExitHook(t *testing.T) {
	const viaExit, viaExitNow = "exit", "now"

	if mode := os.Getenv(exitChildEnv); mode != "" {
		BeforeExit(func() { fmt.Println(exitHookMarker) })
		if mode == viaExitNow {
			ExitNow(ExitInitFailed)
		}
		Exit(ExitInitFailed)
	}

	cases := []struct {
		mode     string
		wantHook bool
	}{
		{viaExit, true},
		{viaExitNow, false},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			child := exec.Command(os.Args[0], "-test.run=^TestExit_BeforeExitHook$")
			child.Env = append(os.Environ(), exitChildEnv+"="+tc.mode)
			out, err := child.Output()

			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != ExitInitFailed {
				t.Fatalf("child ended with %v, want exit code %d\nstdout:\n%s", err, ExitInitFailed, out)
			}
			if got := strings.Contains(string(out), exitHookMarker); got != tc.wantHook {
				t.Errorf("BeforeExit function ran = %v, want %v\nstdout:\n%s", got, tc.wantHook, out)
			}
		})
	}
}

func TestExitCodeError(t *testing.T) {
	t.Run("NewExitError", func(t *testing.T) {
		err := NewExitError(ExitInvalidArgs)
		var exitErr *ExitCodeError
		if !errors.As(err, &exitErr) {
			t.Fatalf("errors.As failed for %T", err)
		}
		if exitErr.Code != ExitInvalidArgs || !exitErr.Silent {
			t.Errorf("got Code=%d Silent=%v, want Code=%d Silent=true", exitErr.Code, exitErr.Silent, ExitInvalidArgs)
		}
		if got := exitErr.Error(); got != "exit status 2" {
			t.Errorf("Error() = %q, want %q", got, "exit status 2")
		}
		if exitErr.Unwrap() != nil {
			t.Errorf("Unwrap() = %v, want nil", exitErr.Unwrap())
		}
	})

	t.Run("wrapped Err", func(t *testing.T) {
		sentinel := errors.New("boom")
		err := &ExitCodeError{Code: ExitGitError, Err: sentinel}
		if !errors.Is(err, sentinel) {
			t.Errorf("errors.Is(err, sentinel) = false, want true")
		}
		if got := err.Error(); got != "boom" {
			t.Errorf("Error() = %q, want %q", got, "boom")
		}
	})

	t.Run("ReturnError writes WtError to stderr", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		origStderr := os.Stderr
		os.Stderr = w
		ret := ReturnError(ExitInvalidArgs, "bad arg", "missing value", "pass --foo")
		w.Close()
		os.Stderr = origStderr

		buf := make([]byte, 4096)
		n, _ := r.Read(buf)
		r.Close()
		gotStderr := string(buf[:n])

		var exitErr *ExitCodeError
		if !errors.As(ret, &exitErr) || exitErr.Code != ExitInvalidArgs || !exitErr.Silent {
			t.Fatalf("ReturnError returned %#v, want silent ExitCodeError(%d)", ret, ExitInvalidArgs)
		}
		for _, want := range []string{"bad arg", "missing value", "pass --foo"} {
			if !strings.Contains(gotStderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, gotStderr)
			}
		}
	})
}
