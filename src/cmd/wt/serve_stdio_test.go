package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	wt "github.com/sahil87/wt/internal/worktree"
	"github.com/spf13/cobra"
)

type serveWorkerClient struct {
	tb     testing.TB
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr *bytes.Buffer
	banner serveBanner
}

func startServeWorker(tb testing.TB, dir string, extraEnv []string) *serveWorkerClient {
	tb.Helper()

	cmd := exec.Command(wtBinary, "serve", "--stdio")
	cmd.Dir = dir
	cmd.Env = isolatedTestEnv(extraEnv)

	inPipe, err := cmd.StdinPipe()
	if err != nil {
		tb.Fatalf("StdinPipe: %v", err)
	}
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		tb.Fatalf("StdoutPipe: %v", err)
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf

	if err := cmd.Start(); err != nil {
		tb.Fatalf("start wt serve --stdio: %v", err)
	}

	reader := bufio.NewReaderSize(outPipe, serveReaderBufSize)
	line, err := readBoundedLine(reader, serveMaxPayloadBytes)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		tb.Fatalf("read banner: %v (stderr: %q)", err, errBuf.String())
	}

	var banner serveBanner
	if err := json.Unmarshal(line, &banner); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		tb.Fatalf("decode banner %q: %v", string(line), err)
	}

	return &serveWorkerClient{
		tb:     tb,
		cmd:    cmd,
		stdin:  inPipe,
		stdout: reader,
		stderr: &errBuf,
		banner: banner,
	}
}

func (c *serveWorkerClient) call(req serveRequest) serveResponse {
	c.tb.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		c.tb.Fatalf("marshal request: %v", err)
	}
	data = append(data, '\n')
	if _, err := c.stdin.Write(data); err != nil {
		c.tb.Fatalf("write request %d: %v", req.ID, err)
	}
	return c.readResponse()
}

func (c *serveWorkerClient) writeRawLine(line string) serveResponse {
	c.tb.Helper()
	if _, err := io.WriteString(c.stdin, line+"\n"); err != nil {
		c.tb.Fatalf("write raw line: %v", err)
	}
	return c.readResponse()
}

func (c *serveWorkerClient) readResponse() serveResponse {
	c.tb.Helper()
	line, err := readBoundedLine(c.stdout, serveMaxPayloadBytes)
	if err != nil {
		c.tb.Fatalf("read response: %v (worker stderr: %q)", err, c.stderr.String())
	}
	var resp serveResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		c.tb.Fatalf("decode response %q: %v", string(line), err)
	}
	return resp
}

func (c *serveWorkerClient) closeAndWait() error {
	_ = c.stdin.Close()
	return c.cmd.Wait()
}

func TestServeStdio_MissingFlagExitsTwo(t *testing.T) {
	repo := createTestRepo(t)
	r := runWt(t, repo, nil, "serve")
	if r.ExitCode != wt.ExitInvalidArgs {
		t.Fatalf("wt serve exit = %d, want %d\nstdout: %q\nstderr: %q", r.ExitCode, wt.ExitInvalidArgs, r.Stdout, r.Stderr)
	}
	if r.Stdout != "" {
		t.Errorf("expected empty stdout, got %q", r.Stdout)
	}
	assertContains(t, r.Stderr, "--stdio")
}

func TestServeStdio_HiddenFromHelpAndHelpDump(t *testing.T) {
	repo := createTestRepo(t)

	helpRes := runWtSuccess(t, repo, nil, "-h")
	assertNotContains(t, helpRes.Stdout, "\n  serve ")

	dumpRes := runWtSuccess(t, repo, nil, "help-dump")
	var doc helpDumpDoc
	if err := json.Unmarshal([]byte(dumpRes.Stdout), &doc); err != nil {
		t.Fatalf("decode help-dump: %v", err)
	}
	for _, c := range doc.Root.Commands {
		if c.Name == serveVerb {
			t.Errorf("help-dump must not expose hidden command %q", serveVerb)
		}
	}
}

func TestServeStdio_RoundTrip(t *testing.T) {
	repo1 := createTestRepo(t)
	repo2 := createTestRepo(t)
	nonRepo := t.TempDir()

	worker := startServeWorker(t, repo1, nil)
	defer func() {
		_ = worker.stdin.Close()
		_ = worker.cmd.Wait()
	}()

	// 1. Banner validation.
	if worker.banner.Protocol != serveProtocolVersion {
		t.Errorf("banner.protocol = %d, want %d", worker.banner.Protocol, serveProtocolVersion)
	}
	if worker.banner.Tool != serveToolName {
		t.Errorf("banner.tool = %q, want %q", worker.banner.Tool, serveToolName)
	}
	if worker.banner.Version == "" {
		t.Error("banner.version must be non-empty")
	}

	// 2. --version
	r := worker.call(serveRequest{ID: 1, Args: []string{"--version"}})
	if r.ID != 1 || r.ExitCode != wt.ExitSuccess {
		t.Fatalf("--version: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}
	assertContains(t, string(r.Stdout), "wt version")

	// 3. open --list --json matches direct CLI output.
	directOpen := runWtSuccess(t, repo1, nil, "open", "--list", "--json")
	r = worker.call(serveRequest{ID: 2, Args: []string{"open", "--list", "--json"}})
	if r.ID != 2 || r.ExitCode != wt.ExitSuccess {
		t.Fatalf("open --list --json: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}
	if string(r.Stdout) != directOpen.Stdout {
		t.Errorf("open --list --json mismatch:\ngot:\n%s\nwant:\n%s", string(r.Stdout), directOpen.Stdout)
	}

	// 4. dir switching across two distinct repos + cwd restoration.
	r = worker.call(serveRequest{ID: 3, Args: []string{"list", "--json"}, Dir: repo2})
	if r.ID != 3 || r.ExitCode != wt.ExitSuccess {
		t.Fatalf("list --json in repo2: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}
	assertContains(t, string(r.Stdout), repo2)

	// Next request omits Dir and must run in repo1 (original worker cwd).
	r = worker.call(serveRequest{ID: 4, Args: []string{"list", "--json"}})
	if r.ID != 4 || r.ExitCode != wt.ExitSuccess {
		t.Fatalf("list --json after restore: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}
	assertContains(t, string(r.Stdout), repo1)

	// 5. Unknown flag → non-zero exit, worker stays alive.
	r = worker.call(serveRequest{ID: 5, Args: []string{"--no-such-flag"}})
	if r.ID != 5 || r.ExitCode == wt.ExitSuccess {
		t.Fatalf("--no-such-flag: expected non-zero exit, got %+v", r)
	}
	assertContains(t, string(r.Stderr), "unknown flag")

	// 6. Subcommand typed exit code (shell-init missing arg → exit 2, empty stdout).
	r = worker.call(serveRequest{ID: 6, Args: []string{"shell-init"}})
	if r.ID != 6 || r.ExitCode != wt.ExitInvalidArgs {
		t.Fatalf("shell-init missing arg: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}
	if len(r.Stdout) != 0 {
		t.Errorf("shell-init usage error must leave stdout empty, got %q", string(r.Stdout))
	}
	assertContains(t, string(r.Stderr), "missing shell argument")

	// 7. Subcommand git error outside repo (list → exit 3).
	r = worker.call(serveRequest{ID: 7, Args: []string{"list"}, Dir: nonRepo})
	if r.ID != 7 || r.ExitCode != wt.ExitGitError {
		t.Fatalf("list in non-repo: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}

	// 8. Recursive serve guard → exit 2.
	r = worker.call(serveRequest{ID: 8, Args: []string{"serve", "--stdio"}})
	if r.ID != 8 || r.ExitCode != wt.ExitInvalidArgs {
		t.Fatalf("recursive serve: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}
	assertContains(t, string(r.Stderr), "serve cannot be invoked recursively")

	// 9. Invalid dir → exit 1, worker stays alive.
	missingDir := filepath.Join(nonRepo, "does-not-exist")
	r = worker.call(serveRequest{ID: 9, Args: []string{"--version"}, Dir: missingDir})
	if r.ID != 9 || r.ExitCode != wt.ExitGeneralError {
		t.Fatalf("missing dir: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}
	if len(r.Stderr) == 0 {
		t.Error("expected stderr error for missing dir")
	}

	// 10. Empty args must not fall back to os.Args[1:] (["serve", "--stdio"]).
	r = worker.call(serveRequest{ID: 10, Args: []string{}})
	if r.ID != 10 || r.ExitCode != wt.ExitSuccess {
		t.Fatalf("empty args: got id=%d exit=%d stderr=%q", r.ID, r.ExitCode, string(r.Stderr))
	}
	assertContains(t, string(r.Stdout), "Usage:")

	// 11. Malformed JSON line returns exit 2 and keeps worker alive.
	r = worker.writeRawLine("{not valid json")
	if r.ExitCode != wt.ExitInvalidArgs {
		t.Fatalf("malformed JSON: got exit=%d, want %d", r.ExitCode, wt.ExitInvalidArgs)
	}
	assertContains(t, string(r.Stderr), "invalid request JSON")

	// 12. Worker still healthy after all errors; EOF exits 0.
	r = worker.call(serveRequest{ID: 12, Args: []string{"--version"}})
	if r.ID != 12 || r.ExitCode != wt.ExitSuccess {
		t.Fatalf("post-error --version: got id=%d exit=%d", r.ID, r.ExitCode)
	}

	if err := worker.closeAndWait(); err != nil {
		t.Fatalf("EOF shutdown failed: %v (stderr: %q)", err, worker.stderr.String())
	}
}

func TestServeStdio_EnvUnsetAndRestore(t *testing.T) {
	repo := createTestRepo(t)
	worker := startServeWorker(t, repo, []string{"TMUX=/tmp/fake-tmux,123,0"})
	defer func() {
		_ = worker.stdin.Close()
		_ = worker.cmd.Wait()
	}()

	hasTmuxEntry := func(raw []byte) bool {
		var apps []openAppRecord
		if err := json.Unmarshal(raw, &apps); err != nil {
			t.Fatalf("decode open --list --json: %v\nraw: %s", err, string(raw))
		}
		for _, a := range apps {
			if a.ID == "tmux_window" {
				return true
			}
		}
		return false
	}

	// With TMUX present, tmux_window is detected (pure env probe, no tmux exec).
	r1 := worker.call(serveRequest{ID: 1, Args: []string{"open", "--list", "--json"}})
	if r1.ExitCode != wt.ExitSuccess || !hasTmuxEntry(r1.Stdout) {
		t.Fatalf("expected tmux_window when TMUX is set; exit=%d stdout=%s", r1.ExitCode, string(r1.Stdout))
	}

	// Unsetting TMUX hides tmux_window for this request only.
	r2 := worker.call(serveRequest{ID: 2, Args: []string{"open", "--list", "--json"}, EnvUnset: []string{"TMUX"}})
	if r2.ExitCode != wt.ExitSuccess || hasTmuxEntry(r2.Stdout) {
		t.Fatalf("expected tmux_window absent with env_unset=[TMUX]; exit=%d stdout=%s", r2.ExitCode, string(r2.Stdout))
	}

	// Subsequent request sees TMUX restored.
	r3 := worker.call(serveRequest{ID: 3, Args: []string{"open", "--list", "--json"}})
	if r3.ExitCode != wt.ExitSuccess || !hasTmuxEntry(r3.Stdout) {
		t.Fatalf("expected TMUX restored on next request; exit=%d stdout=%s", r3.ExitCode, string(r3.Stdout))
	}

	if err := worker.closeAndWait(); err != nil {
		t.Fatalf("EOF shutdown failed: %v", err)
	}
}

// runInProcessServe runs runServeStdio over OS pipes with a custom buildRoot
// factory so tests can exercise large payloads, panics, and timeouts cleanly.
func runInProcessServe(t *testing.T, input string, buildRoot func() *cobra.Command) (lines []string, runErr error) {
	t.Helper()

	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatalf("in pipe: %v", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		t.Fatalf("out pipe: %v", err)
	}

	go func() {
		_, _ = io.WriteString(inW, input)
		_ = inW.Close()
	}()

	var outBuf bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(&outBuf, outR)
		_ = outR.Close()
	}()

	runErr = runServeStdio(inR, outW, buildRoot)
	_ = outW.Close()
	_ = inR.Close()
	<-done

	raw := strings.TrimRight(outBuf.String(), "\n")
	if raw != "" {
		lines = strings.Split(raw, "\n")
	}
	return lines, runErr
}

func TestServeStdio_LargePayloadAndStdin(t *testing.T) {
	stdinPayload := bytes.Repeat([]byte("A\x00\xffZ"), 40*1024) // 160 KiB binary payload
	stderrPayload := bytes.Repeat([]byte("E"), 96*1024)         // 96 KiB (> 64 KiB pipe buffer)

	buildRoot := func() *cobra.Command {
		root := &cobra.Command{Use: "wt", SilenceUsage: true, SilenceErrors: true}
		root.AddCommand(&cobra.Command{
			Use: "echo",
			RunE: func(cmd *cobra.Command, args []string) error {
				data, err := io.ReadAll(os.Stdin)
				if err != nil {
					return err
				}
				if _, err := os.Stdout.Write(data); err != nil {
					return err
				}
				_, err = os.Stderr.Write(stderrPayload)
				return err
			},
		})
		return root
	}

	reqBytes, err := json.Marshal(serveRequest{
		ID:    42,
		Args:  []string{"echo"},
		Stdin: stdinPayload,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	lines, runErr := runInProcessServe(t, string(reqBytes)+"\n", buildRoot)
	if runErr != nil {
		t.Fatalf("runServeStdio returned %v, want nil", runErr)
	}
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2 (banner + response)", len(lines))
	}

	var resp serveResponse
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.ID != 42 || resp.ExitCode != wt.ExitSuccess {
		t.Fatalf("got id=%d exit=%d, want id=42 exit=0", resp.ID, resp.ExitCode)
	}
	if !bytes.Equal(resp.Stdout, stdinPayload) {
		t.Errorf("stdout length = %d, want %d (byte mismatch)", len(resp.Stdout), len(stdinPayload))
	}
	if !bytes.Equal(resp.Stderr, stderrPayload) {
		t.Errorf("stderr length = %d, want %d (byte mismatch)", len(resp.Stderr), len(stderrPayload))
	}
}

func TestServeStdio_PanicContainment(t *testing.T) {
	buildRoot := func() *cobra.Command {
		root := &cobra.Command{Use: "wt", SilenceUsage: true, SilenceErrors: true}
		root.AddCommand(&cobra.Command{
			Use: "boom",
			RunE: func(cmd *cobra.Command, args []string) error {
				fmt.Fprint(os.Stderr, "before-panic\n")
				panic("boom-worker")
			},
		})
		return root
	}

	// Queue two requests; the worker MUST exit after the panic on request 1
	// and never execute request 2.
	input := `{"id":7,"args":["boom"]}` + "\n" + `{"id":8,"args":["--version"]}` + "\n"
	lines, runErr := runInProcessServe(t, input, buildRoot)

	var exitErr *wt.ExitCodeError
	if !errors.As(runErr, &exitErr) || exitErr.Code != wt.ExitGeneralError {
		t.Fatalf("runServeStdio err = %#v, want ExitCodeError(%d)", runErr, wt.ExitGeneralError)
	}
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2 (banner + panic response only)", len(lines))
	}

	var resp serveResponse
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatalf("decode panic response: %v", err)
	}
	if resp.ID != 7 || resp.ExitCode != wt.ExitGeneralError {
		t.Fatalf("got id=%d exit=%d, want id=7 exit=1", resp.ID, resp.ExitCode)
	}
	assertContains(t, string(resp.Stderr), "before-panic")
	assertContains(t, string(resp.Stderr), "panic: boom-worker")
}

func TestServeStdio_TimeoutContext(t *testing.T) {
	buildRoot := func() *cobra.Command {
		root := &cobra.Command{Use: "wt", SilenceUsage: true, SilenceErrors: true}
		root.AddCommand(&cobra.Command{
			Use: "wait-deadline",
			RunE: func(cmd *cobra.Command, args []string) error {
				if _, ok := cmd.Context().Deadline(); !ok {
					return errors.New("expected context deadline")
				}
				<-cmd.Context().Done()
				return cmd.Context().Err()
			},
		})
		return root
	}

	input := `{"id":9,"args":["wait-deadline"],"timeout_ms":30}` + "\n"
	lines, runErr := runInProcessServe(t, input, buildRoot)
	if runErr != nil {
		t.Fatalf("runServeStdio returned %v, want nil", runErr)
	}
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}
	var resp serveResponse
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.ID != 9 || resp.ExitCode != wt.ExitGeneralError {
		t.Fatalf("got id=%d exit=%d, want id=9 exit=1", resp.ID, resp.ExitCode)
	}
	assertContains(t, string(resp.Stderr), "context deadline exceeded")
}

func TestMapRootError_NonSilentExitCodeError(t *testing.T) {
	var buf bytes.Buffer
	code := mapRootError(&wt.ExitCodeError{
		Code:   wt.ExitInvalidArgs,
		Err:    errors.New("bad usage"),
		Silent: false,
	}, &buf)
	if code != wt.ExitInvalidArgs {
		t.Fatalf("code = %d, want %d", code, wt.ExitInvalidArgs)
	}
	if got := buf.String(); got != "bad usage\n" {
		t.Errorf("errOut = %q, want %q", got, "bad usage\n")
	}
}

func TestReadBoundedLine_OversizedLineStaysFramed(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader("0123456789ABCDEF\nok\n"), 8)

	_, err := readBoundedLine(r, 10)
	if !errors.Is(err, errLineTooLong) {
		t.Fatalf("first line err = %v, want errLineTooLong", err)
	}

	line, err := readBoundedLine(r, 10)
	if err != nil {
		t.Fatalf("second line err = %v, want nil", err)
	}
	if string(line) != "ok\n" {
		t.Errorf("second line = %q, want %q", string(line), "ok\n")
	}
}

func BenchmarkServeStdioRoundTrip(b *testing.B) {
	dir := b.TempDir()
	worker := startServeWorker(b, dir, nil)
	defer func() {
		_ = worker.closeAndWait()
	}()

	b.Run("version", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			resp := worker.call(serveRequest{ID: uint64(i + 1), Args: []string{"--version"}})
			if resp.ExitCode != wt.ExitSuccess {
				b.Fatalf("exit %d: %s", resp.ExitCode, string(resp.Stderr))
			}
		}
	})

	b.Run("open_list_json", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			resp := worker.call(serveRequest{ID: uint64(i + 1), Args: []string{"open", "--list", "--json"}})
			if resp.ExitCode != wt.ExitSuccess {
				b.Fatalf("exit %d: %s", resp.ExitCode, string(resp.Stderr))
			}
		}
	})
}
