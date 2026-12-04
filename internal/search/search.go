// Package search runs RustXNG, a SearXNG-compatible metasearch engine, as a child process on
// loopback and queries its JSON API. It replaces rustxng(), search_text() and start_engine() in the
// Python src/server.py.
package search

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"
)

const (
	// startTimeout is how long a new child gets to listen on its port.
	startTimeout = 30 * time.Second
	// requestTimeout bounds one request to the engine.
	requestTimeout = 20 * time.Second
	// maxAnswer bounds the JSON read from the engine.
	maxAnswer = 16 << 20
)

// DefaultLimit and MaxLimit are the number of results a search returns by default and at most.
const (
	DefaultLimit = 8
	MaxLimit     = 20
)

// Engine is a running RustXNG child process.
type Engine struct {
	bin     string
	profile string
	client  *http.Client

	mu     sync.Mutex
	child  *child
	closed bool
}

// child is one run of the binary.
type child struct {
	cmd  *exec.Cmd
	port int
	done chan struct{} // closed when the process has exited
}

func (c *child) exited() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// Start launches the binary at bin on 127.0.0.1 with a free port and waits until it answers.
// The child must die when this process dies, on Windows and Linux.
//
// An empty bin means: the environment variable RUSTXNG_BIN, else rustxng next to this executable,
// else rustxng on PATH.
func Start(ctx context.Context, bin string) (*Engine, error) {
	return StartProfile(ctx, bin, "")
}

// StartProfile is Start with a RustXNG provider profile: standard, full or clean. An empty profile
// leaves the choice to RustXNG ($RUSTXNG_PROFILE, else standard).
func StartProfile(ctx context.Context, bin, profile string) (*Engine, error) {
	path, err := resolve(bin)
	if err != nil {
		return nil, err
	}
	e := &Engine{
		bin:     path,
		profile: profile,
		client: &http.Client{
			Timeout: requestTimeout,
			// A "!!" query asks the engine for a redirect to another website. Following it would load
			// that page from here, outside the checks in the fetch package.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		},
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.startLocked(ctx); err != nil {
		return nil, err
	}
	return e, nil
}

// resolve finds the binary: bin, else $RUSTXNG_BIN, else next to this executable, else PATH.
func resolve(bin string) (string, error) {
	if bin == "" {
		bin = os.Getenv("RUSTXNG_BIN")
	}
	if bin != "" {
		return bin, nil
	}
	name := "rustxng"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if self, err := os.Executable(); err == nil {
		next := filepath.Join(filepath.Dir(self), name)
		if info, err := os.Stat(next); err == nil && !info.IsDir() {
			return next, nil
		}
	}
	if path, err := exec.LookPath("rustxng"); err == nil {
		return path, nil
	}
	return "", errors.New("rustxng not found: set RUSTXNG_BIN, or put it next to the executable or on PATH")
}

// startLocked runs the binary and waits for its port. It retries when the child dies at once,
// since the free port found for it may have been taken in the meantime.
func (e *Engine) startLocked(ctx context.Context) error {
	if e.closed {
		return errors.New("the search engine is closed")
	}
	killWithParent() // before the first child, so that it joins the job
	ensureExecutable(e.bin)
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		port, err := freePort()
		if err != nil {
			return err
		}
		c, err := launch(e.bin, port, e.profile)
		if err != nil {
			return fmt.Errorf("could not start %s: %w", e.bin, err)
		}
		if err := waitForPort(ctx, c, startTimeout); err != nil {
			c.kill()
			last = err
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		e.child = c
		return nil
	}
	return last
}

// ensureExecutable gives the binary its execute bits if a copy lost them, as a plugin cache or an
// unzip tool may do. Errors are ignored: the start reports the real problem.
func ensureExecutable(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 == 0 {
		_ = os.Chmod(path, info.Mode().Perm()|0o755)
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// launch starts the process. The goroutine that starts it keeps its OS thread and waits for the
// process: on Linux the child dies with the thread that created it (Pdeathsig).
func launch(bin string, port int, profile string) (*child, error) {
	args := []string{"--bind", "127.0.0.1", "--port", strconv.Itoa(port)}
	if profile != "" {
		args = append(args, "--profile", profile)
	}
	cmd := exec.Command(bin, args...)
	// Stdout is the MCP stream. The child's output goes to stderr.
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	prepare(cmd)
	c := &child{cmd: cmd, port: port, done: make(chan struct{})}
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		if err := cmd.Start(); err != nil {
			started <- err
			close(c.done)
			return
		}
		started <- nil
		_ = cmd.Wait()
		close(c.done)
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return c, nil
}

// kill stops the child and waits until it is gone.
func (c *child) kill() {
	if c.cmd.Process != nil {
		killTree(c.cmd)
	}
	<-c.done
}

func waitForPort(ctx context.Context, c *child, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(c.port))
	for {
		dialer := net.Dialer{Timeout: time.Second}
		if conn, err := dialer.DialContext(ctx, "tcp", address); err == nil {
			conn.Close()
			return nil
		}
		select {
		case <-c.done:
			return errors.New("the search engine exited before it was ready")
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("the search engine did not start in time")
		case <-tick.C:
		}
	}
}

// running returns the live child, starting a new one if the previous one has died.
func (e *Engine) running(ctx context.Context) (*child, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, errors.New("the search engine is closed")
	}
	if e.child == nil || e.child.exited() {
		if err := e.startLocked(ctx); err != nil {
			return nil, err
		}
	}
	return e.child, nil
}

// Search runs query and returns the text for the agent, formatted as search_text() does in Python.
// Errors are messages meant for the agent.
//
// It returns at most DefaultLimit results. Use SearchN for another number.
func (e *Engine) Search(ctx context.Context, query string) (string, error) {
	return e.SearchN(ctx, query, DefaultLimit)
}

// SearchN is Search with at most limit results.
func (e *Engine) SearchN(ctx context.Context, query string, limit int) (string, error) {
	body, err := e.get(ctx, query)
	if err != nil {
		return "", err
	}
	return Format(body, limit)
}

// get asks the engine and returns the JSON body.
func (e *Engine) get(ctx context.Context, query string) ([]byte, error) {
	deadline := time.Now().Add(startTimeout)
	for {
		c, err := e.running(ctx)
		if err != nil {
			return nil, errors.New("the search engine is not responding")
		}
		address := fmt.Sprintf("http://127.0.0.1:%d/search?q=%s&format=json", c.port, url.QueryEscape(query))
		body, err := e.request(ctx, address)
		var refused *dialError
		if errors.As(err, &refused) && !c.exited() && time.Now().Before(deadline) {
			// The engine takes a moment to start listening.
			select {
			case <-time.After(500 * time.Millisecond):
				continue
			case <-ctx.Done():
				return nil, errors.New("the search engine is not responding")
			}
		}
		return body, err
	}
}

// dialError marks a failure to connect to the engine.
type dialError struct{ error }

func (e *Engine) request(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("the search engine is not responding")
	}
	resp, err := e.client.Do(req)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return nil, &dialError{errors.New("the search engine is not responding")}
		}
		return nil, errors.New("the search engine is not responding")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return nil, errors.New(`"!!" shortcuts are not supported. Remove "!!" from the query`)
	case resp.StatusCode >= 400:
		return nil, fmt.Errorf("the search engine failed: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, errors.New("the search engine is not responding")
	}
	return body, nil
}

// Close stops the child process.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	c := e.child
	e.child = nil
	e.mu.Unlock()
	if c != nil {
		c.kill()
	}
}
