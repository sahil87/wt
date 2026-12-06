package main

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sahil87/shll/src/telemetry/telemetrytest"

	wt "github.com/sahil87/wt/internal/worktree"
)

// releaseVersion is a version the sender treats as a release build.
const releaseVersion = "1.4.0"

// pingDay is the fixed clock the tests start from, so no run straddles a UTC
// midnight.
var pingDay = time.Date(2026, time.March, 10, 12, 0, 0, 0, time.UTC)

// collector is a local stand-in for the telemetry endpoint. It accepts every
// ping and keeps only what the tests assert on: how many arrived, and under
// which tool and version.
type collector struct {
	mu    sync.Mutex
	pings []pingIdentity
}

type pingIdentity struct {
	Tool    string `json:"tool"`
	Version string `json:"version"`
}

func (c *collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var id pingIdentity
	_ = json.NewDecoder(r.Body).Decode(&id)
	c.mu.Lock()
	c.pings = append(c.pings, id)
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (c *collector) received() []pingIdentity {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]pingIdentity(nil), c.pings...)
}

// isolatePing points the sender at a local collector, with a temporary HOME,
// CI and DO_NOT_TRACK cleared, and the clock fixed at pingDay. CI sets
// CI=true, which silences the sender, so every test here goes through
// telemetrytest.Isolate.
func isolatePing(t *testing.T) *collector {
	t.Helper()
	c := &collector{}
	server := httptest.NewServer(c)
	t.Cleanup(server.Close)
	telemetrytest.SetNow(t, func() time.Time { return pingDay })
	telemetrytest.Isolate(t, server.URL)
	return c
}

// runOK stands in for a command that succeeds.
func runOK() int { return wt.ExitSuccess }

func assertPings(t *testing.T, c *collector, want int) {
	t.Helper()
	if got := len(c.received()); got != want {
		t.Fatalf("collector received %d ping(s), want %d", got, want)
	}
}

func TestWithPing_ReleaseBuildPingsOncePerDay(t *testing.T) {
	c := isolatePing(t)

	if code := withPing(releaseVersion, []string{"list"}, runOK); code != wt.ExitSuccess {
		t.Fatalf("withPing returned %d, want the command's exit code %d", code, wt.ExitSuccess)
	}
	assertPings(t, c, 1)
	if got, want := c.received()[0], (pingIdentity{Tool: "wt", Version: releaseVersion}); got != want {
		t.Errorf("ping identified itself as %+v, want %+v", got, want)
	}

	withPing(releaseVersion, []string{"create", "--non-interactive"}, runOK)
	assertPings(t, c, 1) // same UTC day: nothing more

	telemetrytest.SetNow(t, func() time.Time { return pingDay.Add(24 * time.Hour) })
	withPing(releaseVersion, []string{"list"}, runOK)
	assertPings(t, c, 2) // next day: one more
}

func TestWithPing_ReturnsTheCommandExitCode(t *testing.T) {
	isolatePing(t)
	run := func() int { return wt.ExitGitError }
	if code := withPing(releaseVersion, []string{"list"}, run); code != wt.ExitGitError {
		t.Errorf("withPing returned %d, want the command's exit code %d", code, wt.ExitGitError)
	}
}

func TestWithPing_DoNotTrackSendsNothing(t *testing.T) {
	c := isolatePing(t)
	t.Setenv("DO_NOT_TRACK", "1")
	withPing(releaseVersion, []string{"list"}, runOK)
	assertPings(t, c, 0)
}

func TestWithPing_DevelopmentBuildSendsNothing(t *testing.T) {
	// "dev" is the unstamped default; the second is what `just build` stamps
	// between tags (git describe).
	for _, version := range []string{"dev", "v0.1.8-6-g35ffb02"} {
		t.Run(version, func(t *testing.T) {
			c := isolatePing(t)
			withPing(version, []string{"list"}, runOK)
			assertPings(t, c, 0)
		})
	}
}

func TestWithPing_CountsUseAndSkipsPlumbing(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int
	}{
		// The sender's own housekeeping list.
		{"shell-init", []string{"shell-init", "zsh"}, 0},
		{"version flag", []string{"--version"}, 0},
		{"help flag on a subcommand", []string{"create", "--help"}, 0},
		{"help-dump", []string{"help-dump"}, 0},
		{"update", []string{"update", "--skip-brew-update"}, 0},
		// wt's additions (notUse).
		{"skill", []string{"skill"}, 0},
		{"version shorthand", []string{"-v"}, 0},
		{"app registry", []string{"open", "--list", "--json"}, 0},
		{"app registry, flags reversed", []string{"open", "--json", "--list"}, 0},
		// Use, including what other tools run on the user's behalf.
		{"human app table", []string{"open", "--list"}, 1},
		{"launch delegated by another tool", []string{"open", "/some/dir", "-a", "code"}, 1},
		{"worktree named like a flag after --", []string{"open", "--", "--list", "--json"}, 1},
		{"create by another tool", []string{"create", "--non-interactive", "--json"}, 1},
		{"list as JSON", []string{"list", "--json"}, 1},
		{"go", []string{"go", "swift-fox"}, 1},
		{"delete", []string{"delete", "swift-fox"}, 1},
		{"init", []string{"init"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := isolatePing(t)
			withPing(releaseVersion, tc.args, runOK)
			assertPings(t, c, tc.want)
		})
	}
}

// pingExitChildEnv carries the collector URL to the child process of
// TestWithPing_WaitsOnExitPaths; its presence is what makes that test the
// child.
const pingExitChildEnv = "WT_TEST_PING_EXIT_COLLECTOR"

// TestWithPing_WaitsOnExitPaths proves the ping gets its bounded wait on the
// paths that leave through wt.Exit instead of returning to withPing. Only a
// real process exit can show that, so the test re-runs itself as a child that
// fails the way a subcommand does (wt.ExitWithError). Without the BeforeExit
// registration the child would be gone before the request left.
func TestWithPing_WaitsOnExitPaths(t *testing.T) {
	if endpoint := os.Getenv(pingExitChildEnv); endpoint != "" {
		// Only the parent below sets the variable, to its own local server.
		// Refuse anything else before the sender is switched on.
		if u, err := url.Parse(endpoint); err != nil || !net.ParseIP(u.Hostname()).IsLoopback() {
			t.Fatalf("%s must be a loopback URL, got %q", pingExitChildEnv, endpoint)
		}
		telemetrytest.Isolate(t, endpoint)
		withPing(releaseVersion, []string{"list"}, func() int {
			wt.ExitWithError(wt.ExitGitError, "child failure", "exercising the exit path", "")
			return wt.ExitSuccess
		})
		t.Fatal("wt.ExitWithError returned")
	}

	c := &collector{}
	server := httptest.NewServer(c)
	t.Cleanup(server.Close)

	child := exec.Command(os.Args[0], "-test.run=^TestWithPing_WaitsOnExitPaths$")
	// The child exits without running test cleanups, so its temporary
	// directories go under this test's, which is removed for it.
	child.Env = append(os.Environ(), pingExitChildEnv+"="+server.URL, "TMPDIR="+t.TempDir())
	out, err := child.CombinedOutput()

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != wt.ExitGitError {
		t.Fatalf("child ended with %v, want exit code %d\noutput:\n%s", err, wt.ExitGitError, out)
	}
	assertPings(t, c, 1)
}

// TestExit_NoBareOsExit keeps "the ping is waited for on every exit a command
// takes" true as the code grows: os.Exit skips the function registered with
// wt.BeforeExit, so only wt.Exit and wt.ExitNow themselves and main's final
// exit (which follows withPing's own Wait) may call it.
func TestExit_NoBareOsExit(t *testing.T) {
	root := mustGetModuleRoot()
	allowed := map[string]bool{
		filepath.Join("cmd", "wt", "main.go"):              true,
		filepath.Join("internal", "worktree", "errors.go"): true,
	}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if allowed[rel] {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "os" && sel.Sel.Name == "Exit" {
				t.Errorf("%s: os.Exit skips the exit hook — call wt.Exit (or wt.ExitNow from a signal handler)", fset.Position(sel.Pos()))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
}
