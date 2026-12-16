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

	"github.com/sahil87/shll/src/telemetry"
	"github.com/sahil87/shll/src/telemetry/telemetrytest"

	wt "github.com/sahil87/wt/internal/worktree"
)

// releaseVersion is a version the library treats as a release build.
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

// isolatePing points the upload at a local collector, with a temporary HOME,
// CI and DO_NOT_TRACK cleared, and the clock fixed at pingDay. Under
// telemetrytest.Isolate the upload a real run leaves to `shll telemetry flush`
// runs inside this process, so the collector sees the ping without a shll
// binary on PATH and nothing is started in the background. CI sets CI=true,
// which silences the library, so every test here goes through it.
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
		// The library's own housekeeping list (telemetry.Housekeeping).
		{"shell-init", []string{"shell-init", "zsh"}, 0},
		{"version flag", []string{"--version"}, 0},
		{"version shorthand", []string{"-v"}, 0},
		{"help flag on a subcommand", []string{"create", "--help"}, 0},
		{"help-dump", []string{"help-dump"}, 0},
		{"update", []string{"update", "--skip-brew-update"}, 0},
		{"skill", []string{"skill"}, 0},
		// wt's own additions (notUse).
		{"app registry", []string{"open", "--list", "--json"}, 0},
		{"app registry, flags reversed", []string{"open", "--json", "--list"}, 0},
		{"stdio worker plumbing", []string{"serve", "--stdio"}, 0},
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

// TestWithPing_WaitsOnExitPaths proves Wait still runs on the paths that leave
// through wt.Exit instead of returning to withPing. Only a real process exit
// can show that, so the test re-runs itself as a child that fails the way a
// subcommand does (wt.ExitWithError). Under telemetrytest the upload runs in
// the child's own process, so without the BeforeExit registration the child
// would be gone before the request left. A real run has no such wait: the
// upload belongs to `shll telemetry flush`, in another process.
func TestWithPing_WaitsOnExitPaths(t *testing.T) {
	if endpoint := os.Getenv(pingExitChildEnv); endpoint != "" {
		// Only the parent below sets the variable, to its own local server.
		// Refuse anything else before the upload is switched on.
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

// TestExit_NoBareOsExit keeps "the exit hook runs on every exit a command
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

// TestExit_NoDirectSubcommandExit ensures no non-test file under cmd/wt calls
// wt.Exit or wt.ExitWithError. Subcommands must return *wt.ExitCodeError via
// RunE so `wt serve --stdio` can capture typed exit codes without terminating
// the persistent worker process (only wt.ExitNow from signal handlers is
// permitted).
func TestExit_NoDirectSubcommandExit(t *testing.T) {
	cmdDir := filepath.Join(mustGetModuleRoot(), "cmd", "wt")
	fset := token.NewFileSet()
	err := filepath.WalkDir(cmdDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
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
			pkg, ok := sel.X.(*ast.Ident)
			if ok && pkg.Name == "wt" && (sel.Sel.Name == "Exit" || sel.Sel.Name == "ExitWithError") {
				t.Errorf("%s: wt.%s terminates the process and would kill `wt serve --stdio` — return wt.NewExitError or wt.ReturnError instead", fset.Position(sel.Pos()), sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", cmdDir, err)
	}
}

// TestNotUse_AppRegistryAndServe pins wt's own filter: `skill` and a leading
// `-v` are the library's to skip (telemetry.Housekeeping), while notUse skips
// the app registry (`open --list --json`) and hidden worker plumbing (`serve`).
func TestNotUse_AppRegistryAndServe(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"app registry", []string{"open", "--list", "--json"}, true},
		{"app registry, flags reversed", []string{"open", "--json", "--list"}, true},
		{"stdio worker", []string{"serve", "--stdio"}, true},
		{"bare serve", []string{"serve"}, true},
		{"human app table", []string{"open", "--list"}, false},
		{"flags after --", []string{"open", "--", "--list", "--json"}, false},
		{"skill, left to the library", []string{"skill"}, false},
		{"version shorthand, left to the library", []string{"-v"}, false},
		{"no arguments", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := notUse(tc.args); got != tc.want {
				t.Errorf("notUse(%q) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
	for _, args := range [][]string{{"skill"}, {"-v"}} {
		if !telemetry.Housekeeping(args) {
			t.Errorf("telemetry.Housekeeping(%q) = false: the library no longer skips it, so notUse must", args)
		}
	}
}

// networkPackages are the standard-library packages that mark a binary as
// carrying an HTTP client and a TLS stack.
var networkPackages = []string{"net/http", "crypto/tls"}

// TestBinary_LinksNoNetworkCode fails if the wt binary would link network
// code again. wt makes no request of its own: the telemetry library records
// the use locally and `shll telemetry flush` uploads it, which is what keeps
// the binary about 6 MB smaller than it was when wt posted the ping itself.
// Test files may import net/http (this one does, for the local collector);
// `go list -deps` on the command package leaves them out.
func TestBinary_LinksNoNetworkCode(t *testing.T) {
	list := exec.Command("go", "list", "-deps", "./cmd/wt")
	list.Dir = mustGetModuleRoot()
	var stderr strings.Builder
	list.Stderr = &stderr
	out, err := list.Output()
	if err != nil {
		t.Fatalf("go list -deps ./cmd/wt: %v\n%s", err, stderr.String())
	}
	deps := strings.Fields(string(out))
	if len(deps) == 0 {
		t.Fatal("go list -deps ./cmd/wt printed no packages")
	}
	for _, dep := range deps {
		for _, banned := range networkPackages {
			if dep == banned {
				t.Errorf("cmd/wt links %s: wt must make no network request (find the importer with `go list -deps -f '{{.ImportPath}}: {{.Imports}}' ./cmd/wt`)", banned)
			}
		}
	}
}
