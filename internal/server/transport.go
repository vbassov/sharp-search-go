package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxBody is the largest request body over HTTP.
const maxBody = 1 << 20

// RunStdio serves MCP as newline-delimited JSON-RPC on in and out until in ends. At the end of in,
// calls in flight still finish: the SDK would drop them.
func RunStdio(ctx context.Context, s *mcp.Server, in io.Reader, out io.Writer) error {
	p := &pending{ids: map[string]bool{}, idle: make(chan struct{}, 1)}
	w := &lineWriter{out: out, p: p}
	t := &mcp.IOTransport{
		Reader:        &lineReader{in: bufio.NewReader(in), p: p, w: w, ctx: ctx},
		Writer:        w,
		MaxLineLength: -1,
	}
	return s.Run(ctx, t)
}

// pending tracks the requests that have no response yet.
type pending struct {
	mu   sync.Mutex
	ids  map[string]bool
	idle chan struct{} // signalled when ids becomes empty
}

func (p *pending) add(id string) {
	p.mu.Lock()
	p.ids[id] = true
	p.mu.Unlock()
}

func (p *pending) remove(id string) {
	p.mu.Lock()
	delete(p.ids, id)
	empty := len(p.ids) == 0
	p.mu.Unlock()
	if empty {
		select {
		case p.idle <- struct{}{}:
		default:
		}
	}
}

func (p *pending) empty() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.ids) == 0
}

// envelope is the part of a JSON-RPC message that decides whether it is a request or a response.
type envelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (e *envelope) hasID() bool { return len(e.ID) > 0 && string(e.ID) != "null" }

// lineReader reads the requests. At the end of the input it waits for the responses still owed
// before it reports the end to the SDK, which closes the connection at once.
type lineReader struct {
	in   *bufio.Reader
	p    *pending
	w    *lineWriter
	ctx  context.Context
	rest []byte
}

func (r *lineReader) Read(buf []byte) (int, error) {
	for len(r.rest) == 0 {
		line, err := r.in.ReadBytes('\n')
		if len(line) > 0 && r.see(line) {
			if line[len(line)-1] != '\n' {
				line = append(line, '\n')
			}
			r.rest = line
		} else if len(line) == 0 && err != nil {
			// A client that sent its last call and closed the pipe still expects the response.
			for !r.p.empty() {
				select {
				case <-r.p.idle:
				case <-r.ctx.Done():
					return 0, err
				}
			}
			return 0, err
		}
	}
	n := copy(buf, r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

// see notes the requests. It answers the lines that the SDK would end the session over, as the
// Python does, and returns whether the SDK should get the line.
func (r *lineReader) see(line []byte) bool {
	if len(bytes.TrimSpace(line)) == 0 {
		return false
	}
	var raw json.RawMessage
	if json.Unmarshal(line, &raw) != nil {
		r.w.send(`{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`)
		return false
	}
	var m envelope
	if json.Unmarshal(line, &m) != nil {
		r.w.send(`{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"Invalid Request"}}`)
		return false
	}
	if m.Method == "" {
		// Not a request or a notification. Nothing here sends requests to the client, so there is
		// nothing it could be a response to.
		if m.hasID() {
			r.w.send(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"error":{"code":-32601,"message":"Method not found"}}`)
		}
		return false
	}
	switch {
	case m.Method == "notifications/cancelled":
		// The SDK drops the response of a cancelled request.
		var params struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(m.Params, &params) == nil && len(params.RequestID) > 0 {
			r.p.remove(string(params.RequestID))
		}
	case m.hasID():
		r.p.add(string(m.ID))
	}
	return true
}

func (r *lineReader) Close() error { return nil }

// lineWriter writes the responses and notes which requests they answer.
type lineWriter struct {
	mu   sync.Mutex
	out  io.Writer
	p    *pending
	line []byte
}

func (w *lineWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.out.Write(data)
	w.line = append(w.line, data[:n]...)
	for {
		i := bytes.IndexByte(w.line, '\n')
		if i < 0 {
			break
		}
		var m envelope
		if json.Unmarshal(w.line[:i], &m) == nil && m.Method == "" && m.hasID() {
			w.p.remove(string(m.ID))
		}
		w.line = w.line[i+1:]
	}
	return n, err
}

// send writes a message of our own.
func (w *lineWriter) send(message string) {
	_, _ = w.Write([]byte(message + "\n"))
}

func (w *lineWriter) Close() error { return nil }

// Handler returns the Streamable HTTP endpoint without streaming or sessions: each POST gets one
// JSON response. It serves /mcp only, and only to requests that carry no foreign Origin, so that
// websites can't reach the server through a browser.
func Handler(s *mcp.Server) http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		Stateless:           true,
		JSONResponse:        true,
		MaxRequestBodyBytes: maxBody,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		origin := "http://localhost"
		if o := r.Header.Get("Origin"); o != "" {
			origin = o
		}
		if u, err := url.Parse(origin); err != nil || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") {
			http.Error(w, "", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
}

// ServeHTTP serves Handler on addr until ctx ends.
func ServeHTTP(ctx context.Context, s *mcp.Server, addr string, ready func(net.Addr)) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if ready != nil {
		ready(l.Addr())
	}
	srv := &http.Server{Handler: Handler(s), ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutdown)
		case <-done:
		}
	}()
	err = srv.Serve(l)
	close(done)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
