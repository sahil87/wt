package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	wt "github.com/sahil87/wt/internal/worktree"
	"github.com/spf13/cobra"
)

const (
	serveProtocolVersion = 1
	serveToolName        = "wt"
	serveVerb            = "serve"
	serveReaderBufSize   = 64 * 1024
	serveMaxPayloadBytes = 16 << 20 // 16 MiB
	serveRecursiveErrMsg = "serve cannot be invoked recursively\n"
	serveMissingStdioMsg = "wt serve requires --stdio\n"
)

var errLineTooLong = errors.New("request line exceeds 16 MiB limit")

type serveBanner struct {
	Protocol int    `json:"protocol"`
	Tool     string `json:"tool"`
	Version  string `json:"version"`
}

type serveRequest struct {
	ID        uint64   `json:"id"`
	Args      []string `json:"args"`
	Dir       string   `json:"dir,omitempty"`
	Stdin     []byte   `json:"stdin_b64,omitempty"`
	EnvUnset  []string `json:"env_unset,omitempty"`
	TimeoutMS int      `json:"timeout_ms,omitempty"`
}

type serveResponse struct {
	ID       uint64 `json:"id"`
	ExitCode int    `json:"exit_code"`
	Stdout   []byte `json:"stdout_b64,omitempty"`
	Stderr   []byte `json:"stderr_b64,omitempty"`
}

func serveCmd() *cobra.Command {
	var stdio bool

	cmd := &cobra.Command{
		Use:           serveVerb,
		Short:         "Run persistent stdio NDJSON v1 worker (internal IPC)",
		Hidden:        true,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !stdio {
				fmt.Fprint(cmd.ErrOrStderr(), serveMissingStdioMsg)
				return wt.NewExitError(wt.ExitInvalidArgs)
			}
			return runServeStdio(os.Stdin, os.Stdout, newRootCmd)
		},
	}

	cmd.Flags().BoolVar(&stdio, "stdio", false, "Serve NDJSON v1 requests over stdin/stdout")

	return cmd
}

// runServeStdio runs the NDJSON v1 worker loop on protoIn/protoOut.
// Immediately redirects os.Stdout to os.Stderr before entering the loop so
// stray writes outside a request can never corrupt NDJSON framing.
func runServeStdio(protoIn, protoOut *os.File, buildRoot func() *cobra.Command) error {
	origStdin, origStdout, origStderr := os.Stdin, os.Stdout, os.Stderr
	os.Stdout = origStderr
	defer func() {
		os.Stdin = origStdin
		os.Stdout = origStdout
		os.Stderr = origStderr
	}()

	reader := bufio.NewReaderSize(protoIn, serveReaderBufSize)
	writer := bufio.NewWriter(protoOut)

	banner := serveBanner{
		Protocol: serveProtocolVersion,
		Tool:     serveToolName,
		Version:  version,
	}
	if err := writeJSONLine(writer, banner); err != nil {
		return err
	}

	for {
		line, err := readBoundedLine(reader, serveMaxPayloadBytes)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if errors.Is(err, errLineTooLong) {
			resp := serveResponse{
				ExitCode: wt.ExitInvalidArgs,
				Stderr:   []byte(err.Error() + "\n"),
			}
			if wErr := writeJSONLine(writer, resp); wErr != nil {
				return wErr
			}
			continue
		}
		if err != nil {
			return err
		}

		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}

		var req serveRequest
		if err := json.Unmarshal(trimmed, &req); err != nil {
			resp := serveResponse{
				ExitCode: wt.ExitInvalidArgs,
				Stderr:   []byte("invalid request JSON: " + err.Error() + "\n"),
			}
			if wErr := writeJSONLine(writer, resp); wErr != nil {
				return wErr
			}
			continue
		}

		resp, panicked := executeServeRequest(req, buildRoot, origStdin, origStderr)
		if err := writeJSONLine(writer, resp); err != nil {
			return err
		}
		if panicked {
			return wt.NewExitError(wt.ExitGeneralError)
		}
	}
}

func writeJSONLine(w *bufio.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if _, err := w.Write(data); err != nil {
		return err
	}
	return w.Flush()
}

// readBoundedLine reads one newline-delimited line up to limit bytes. If a line
// exceeds limit, the remainder up to the next newline (or EOF) is discarded so
// framing stays aligned and errLineTooLong is returned.
func readBoundedLine(r *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	tooLong := false

	for {
		chunk, err := r.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(chunk) > limit {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		if err == nil {
			if tooLong {
				return nil, errLineTooLong
			}
			return buf, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if tooLong {
				return nil, errLineTooLong
			}
			if len(buf) > 0 {
				return buf, nil
			}
			return nil, io.EOF
		}
		return nil, err
	}
}

func executeServeRequest(
	req serveRequest,
	buildRoot func() *cobra.Command,
	origStdin, origStderr *os.File,
) (resp serveResponse, panicked bool) {
	resp.ID = req.ID

	if len(req.Args) > 0 && req.Args[0] == serveVerb {
		resp.ExitCode = wt.ExitInvalidArgs
		resp.Stderr = []byte(serveRecursiveErrMsg)
		return resp, false
	}

	var cap *stdioCapture
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			resp.ExitCode = wt.ExitGeneralError
			if cap != nil {
				resp.Stdout, resp.Stderr = cap.finish()
			}
			panicMsg := fmt.Sprintf("panic: %v\n", r)
			resp.Stderr = append(resp.Stderr, panicMsg...)
		}
	}()

	restoreDir, dirErr := applyRequestDir(req.Dir)
	if dirErr != nil {
		resp.ExitCode = wt.ExitGeneralError
		resp.Stderr = []byte(dirErr.Error() + "\n")
		return resp, false
	}
	defer restoreDir()

	restoreEnv := applyEnvUnset(req.EnvUnset)
	defer restoreEnv()

	var capErr error
	cap, capErr = startStdioCapture(req.Stdin, origStdin, origStderr)
	if capErr != nil {
		resp.ExitCode = wt.ExitGeneralError
		resp.Stderr = []byte(capErr.Error() + "\n")
		return resp, false
	}
	defer cap.finish()

	ctx := context.Background()
	if req.TimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
		defer cancel()
	}

	args := req.Args
	if args == nil {
		args = []string{}
	}

	root := buildRoot()
	root.SetArgs(args)
	root.SetIn(cap.inR)
	root.SetOut(cap.outW)
	root.SetErr(cap.errW)
	root.SetContext(ctx)

	execErr := root.ExecuteContext(ctx)
	exitCode := mapRootError(execErr, cap.errW)

	stdout, stderr := cap.finish()
	resp.ExitCode = exitCode
	resp.Stdout = stdout
	resp.Stderr = stderr
	return resp, false
}

type stdioCapture struct {
	inR, inW   *os.File
	outR, outW *os.File
	errR, errW *os.File

	origStdin  *os.File
	origStderr *os.File

	wg     sync.WaitGroup
	stdout []byte
	stderr []byte
	once   sync.Once
}

func startStdioCapture(stdinData []byte, origStdin, origStderr *os.File) (*stdioCapture, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, err
	}

	c := &stdioCapture{
		inR: inR, inW: inW,
		outR: outR, outW: outW,
		errR: errR, errW: errW,
		origStdin:  origStdin,
		origStderr: origStderr,
	}

	if len(stdinData) == 0 {
		_ = inW.Close()
	} else {
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			_, _ = inW.Write(stdinData)
			_ = inW.Close()
		}()
	}

	c.wg.Add(2)
	go func() {
		defer c.wg.Done()
		c.stdout = drainPipeCapped(outR, serveMaxPayloadBytes)
	}()
	go func() {
		defer c.wg.Done()
		c.stderr = drainPipeCapped(errR, serveMaxPayloadBytes)
	}()

	os.Stdin = inR
	os.Stdout = outW
	os.Stderr = errW
	return c, nil
}

// finish closes pipe write ends, restores process stdio (keeping os.Stdout
// redirected to origStderr while the serve loop remains active), waits for
// drain goroutines, and returns captured bytes. Safe to call multiple times.
func (c *stdioCapture) finish() ([]byte, []byte) {
	c.once.Do(func() {
		os.Stdin = c.origStdin
		os.Stdout = c.origStderr
		os.Stderr = c.origStderr

		_ = c.outW.Close()
		_ = c.errW.Close()
		_ = c.inR.Close()

		c.wg.Wait()
	})
	return c.stdout, c.stderr
}

func drainPipeCapped(r *os.File, limit int64) []byte {
	defer r.Close()
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, io.LimitReader(r, limit))
	_, _ = io.Copy(io.Discard, r)
	if buf.Len() == 0 {
		return nil
	}
	return buf.Bytes()
}

func applyRequestDir(dir string) (func(), error) {
	origDir, wdErr := os.Getwd()
	if dir != "" {
		if err := os.Chdir(dir); err != nil {
			return nil, err
		}
	}
	return func() {
		if wdErr == nil {
			_ = os.Chdir(origDir)
		}
	}, nil
}

type savedEnvVar struct {
	name    string
	val     string
	existed bool
}

func applyEnvUnset(names []string) func() {
	if len(names) == 0 {
		return func() {}
	}
	saved := make([]savedEnvVar, len(names))
	for i, name := range names {
		val, ok := os.LookupEnv(name)
		saved[i] = savedEnvVar{name: name, val: val, existed: ok}
		_ = os.Unsetenv(name)
	}
	return func() {
		for i := len(saved) - 1; i >= 0; i-- {
			if saved[i].existed {
				_ = os.Setenv(saved[i].name, saved[i].val)
			} else {
				_ = os.Unsetenv(saved[i].name)
			}
		}
	}
}
