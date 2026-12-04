// Package challenge solves JavaScript bot checks: it runs a page's own scripts offline in goja and
// reports the first navigation they trigger. It replaces challenge/challenge.mjs (Deno + happy-dom).
//
// The scripts are untrusted, so Run never runs them in the calling process. It starts the current
// binary again as "<exe> __challenge" and gives it the page on stdin. The child (ChildMain) runs the
// solver and prints one JSON line. Four limits apply, from the softest to the hardest:
//
//   - the solver stops the scripts after waitFor (vm.Interrupt) and when the Go heap passes a soft cap;
//   - the child limits its own address space where the platform allows it (Linux: RLIMIT_DATA);
//   - the parent puts the child in a Windows job object with a hard memory limit;
//   - the parent kills the child after hardTimeout, whatever it is doing.
package challenge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"time"
)

// Step is the request the page's scripts asked the browser to make.
type Step struct {
	Method string
	URL    string
	Body   string // empty for GET and HEAD
	Type   string // Content-Type of Body
	Cookie string // document.cookie after the scripts ran
}

const (
	// childArg is the argument that selects the hidden child mode of the binary.
	childArg = "__challenge"
	// waitFor is how long the page's timers may run (WAIT_MS in challenge.mjs).
	waitFor = 5 * time.Second
	// memoryLimit is the hard limit of the child process, in bytes.
	memoryLimit = 400 << 20
	// heapSoftCap is where the solver gives up on its own, before the hard limit is reached.
	heapSoftCap = 200 << 20
	// goMemoryLimit makes the Go collector work harder as the child approaches the hard limit.
	goMemoryLimit = 300 << 20
	// maxInput is the largest page the child reads.
	maxInput = 32 << 20
	// maxOutput is the most the parent keeps of the child's output.
	maxOutput = 1 << 20
)

var (
	// hardTimeout is the longest the whole child process may live (CHALLENGE_SECONDS in fetch.py).
	hardTimeout = 10 * time.Second
	// exePath is the binary that Run starts as the child. Empty means the current executable.
	exePath string
	// childEnv is the whole environment of the child. The scripts need none, so it is empty, except
	// in tests, which use it to switch the test binary into child mode.
	childEnv []string
	// childStderr receives the child's standard error. Nil discards it. Tests use it to see crashes.
	childStderr io.Writer
	// heapWatchdog turns the soft heap cap on. Tests turn it off to reach the hard limits.
	heapWatchdog = true
)

// request is what the parent sends to the child.
type request struct {
	URL  string `json:"url"`
	HTML string `json:"html"`
}

// wire is the child's answer, with the keys of the Python solver.
type wire struct {
	Method string `json:"method,omitempty"`
	URL    string `json:"url,omitempty"`
	Body   string `json:"body,omitempty"`
	Type   string `json:"type,omitempty"`
	Cookie string `json:"cookie,omitempty"`
}

// Run executes the scripts of html (the page fetched from address) with no network and returns the
// first navigation, or nil if there is none within the time limit. An error means the run failed.
func Run(ctx context.Context, address, html string) (*Step, error) {
	exe := exePath
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return nil, fmt.Errorf("challenge: cannot find the executable: %w", err)
		}
	}
	input, err := json.Marshal(request{URL: address, HTML: html})
	if err != nil {
		return nil, fmt.Errorf("challenge: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, hardTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, childArg)
	cmd.Stdin = bytes.NewReader(input)
	var out cappedBuffer
	cmd.Stdout = &out
	cmd.Stderr = childStderr
	cmd.Env = append([]string{}, childEnv...)
	cmd.WaitDelay = time.Second
	prepare(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("challenge: cannot start the solver: %w", err)
	}
	release, err := confine(cmd.Process)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("challenge: cannot limit the solver: %w", err)
	}
	defer release()

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("challenge: the solver did not finish: %w", ctx.Err())
	}
	if waitErr != nil {
		return nil, fmt.Errorf("challenge: the solver failed: %w", waitErr)
	}
	return parseAnswer(out.Bytes())
}

// parseAnswer reads the last line of the child's output.
func parseAnswer(raw []byte) (*Step, error) {
	line := strings.TrimSpace(string(raw))
	if i := strings.LastIndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[i+1:])
	}
	var w wire
	if err := json.Unmarshal([]byte(line), &w); err != nil {
		return nil, fmt.Errorf("challenge: the solver gave an unreadable answer: %w", err)
	}
	if w.Method == "" || w.URL == "" {
		return nil, nil
	}
	return &Step{Method: w.Method, URL: w.URL, Body: w.Body, Type: w.Type, Cookie: w.Cookie}, nil
}

// cappedBuffer keeps the first maxOutput bytes and drops the rest, so that a hostile child cannot
// fill the memory of the parent.
type cappedBuffer struct{ buf bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := maxOutput - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *cappedBuffer) Bytes() []byte { return b.buf.Bytes() }

// ChildMain is the entry point of the hidden "__challenge" mode, where the binary re-runs itself as
// a child process under memory and time limits. It reads {"url","html"} from stdin and prints the
// Step as JSON ({} if none). It returns the process exit code.
//
// A crash in the solver is not an error: the page just has no navigation, so it prints {} and
// returns 0. Only input that cannot be read returns 1.
func ChildMain() (code int) {
	defer func() {
		if recover() != nil {
			printStep(nil)
			code = 0
		}
	}()
	limitSelf()
	debug.SetMemoryLimit(goMemoryLimit)
	debug.SetMaxStack(256 << 20)
	// A fatal error such as "out of memory" should end the process at once. Nobody reads the
	// traceback, and printing one can stall a process that has no memory left.
	debug.SetTraceback("none")
	// Pages read the time zone. UTC is what navigator and Intl report.
	time.Local = time.UTC

	raw, err := io.ReadAll(io.LimitReader(os.Stdin, maxInput))
	var req request
	if err == nil {
		err = json.Unmarshal(raw, &req)
	}
	if err != nil {
		printStep(nil)
		return 1
	}
	printStep(solve(req.URL, req.HTML, waitFor))
	return 0
}

func printStep(s *Step) {
	var w wire
	if s != nil {
		w = wire{Method: s.Method, URL: s.URL, Body: s.Body, Type: s.Type, Cookie: s.Cookie}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(w)
}
