package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		args []string
		want options
		ok   bool
	}{
		{nil, options{addr: "127.0.0.1:8080"}, true},
		{[]string{"--http"}, options{http: true, addr: "127.0.0.1:8080"}, true},
		{[]string{"--no-fallbacks", "--http"}, options{http: true, noFallbacks: true, addr: "127.0.0.1:8080"}, true},
		{[]string{"--scripts"}, options{scripts: true, addr: "127.0.0.1:8080"}, true},
		{[]string{"--profile", "full"}, options{profile: "full", addr: "127.0.0.1:8080"}, true},
		{[]string{"--profile=clean", "--http"}, options{http: true, profile: "clean", addr: "127.0.0.1:8080"}, true},
		{[]string{"--save-dir", "/tmp/pages"}, options{saveDir: "/tmp/pages", addr: "127.0.0.1:8080"}, true},
		{[]string{"--save-dir=C:\\pages", "--http"}, options{http: true, saveDir: "C:\\pages", addr: "127.0.0.1:8080"}, true},
		{[]string{"--save-dir"}, options{}, false},
		{[]string{"--save-dir="}, options{}, false},
		{[]string{"--save-dir", ""}, options{}, false},
		{[]string{"--profile"}, options{}, false},
		{[]string{"--profile=bing"}, options{}, false},
		{[]string{"--http", "--addr", "0.0.0.0:9000"}, options{http: true, addr: "0.0.0.0:9000"}, true},
		{[]string{"--addr=[::1]:1"}, options{addr: "[::1]:1"}, true},
		{[]string{"--addr"}, options{}, false},
		{[]string{"--addr="}, options{}, false},
		{[]string{"--verbose"}, options{}, false},
		{[]string{"http"}, options{}, false},
	} {
		got, ok := parse(c.args)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("parse(%q) = %+v, %v; want %+v, %v", c.args, got, ok, c.want, c.ok)
		}
	}
}

// build compiles the command into a temporary directory.
func build(t *testing.T) string {
	t.Helper()
	name := "sharp-search"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(t.TempDir(), name)
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// stdio runs the binary, sends the lines on stdin, closes it, and returns stdout and stderr.
func stdio(t *testing.T, bin string, env []string, args []string, lines ...string) (string, string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the process did not exit 0 when stdin closed: %v\nstderr: %s", err, stderr.String())
		}
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("the process did not exit when stdin closed\nstderr: %s", stderr.String())
	}
	return stdout.String(), stderr.String()
}

const (
	initialize  = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"check","version":"1"}}}`
	initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	list        = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	searchCall  = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search","arguments":{"query":"golang","limit":3}}}`
	private     = `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"fetch","arguments":{"url":"http://192.168.1.1/"}}}`
	shortcut    = `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search","arguments":{"query":"!!w golang"}}}`
)

// onlyProtocol checks that every line of stdout is a JSON-RPC message, and indexes them by id.
func onlyProtocol(t *testing.T, stdout string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		var m struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &m); err != nil || m.JSONRPC != "2.0" {
			t.Fatalf("stdout carries something else than the protocol: %q", line)
		}
		got[string(m.ID)] = line
	}
	return got
}

// Without a search engine, the server still starts, answers, keeps stdout clean and exits 0.
func TestStdioWithoutEngine(t *testing.T) {
	bin := build(t)
	missing := filepath.Join(t.TempDir(), "no-such-rustxng")
	stdout, stderr := stdio(t, bin, []string{"RUSTXNG_BIN=" + missing}, nil, initialize, initialized, list, searchCall, private)
	got := onlyProtocol(t, stdout)
	if len(got) != 4 {
		t.Fatalf("%d responses: %s", len(got), stdout)
	}
	if !strings.Contains(got["2"], `"isError":true`) || !strings.Contains(got["2"], "the search engine is not available") {
		t.Errorf("search: %s", got["2"])
	}
	if !strings.Contains(stderr, "could not start") {
		t.Errorf("stderr: %q", stderr)
	}
}

// TestStdioSmoke runs the real binary against the real engine: RUSTXNG_BIN=path go test .
func TestStdioSmoke(t *testing.T) {
	rustxng := os.Getenv("RUSTXNG_BIN")
	if rustxng == "" {
		t.Skip("RUSTXNG_BIN is not set")
	}
	bin := build(t)
	stdout, _ := stdio(t, bin, nil, nil, initialize, initialized, list, searchCall, private, shortcut)
	got := onlyProtocol(t, stdout)
	if len(got) != 5 {
		t.Fatalf("%d responses: %s", len(got), stdout)
	}
	for id, want := range map[string]string{
		"0": `"serverInfo":{"name":"sharp-search"`,
		"1": `"name":"search"`,
		"2": `"text":"1. `,
		"3": "is not a public address",
		"4": "shortcuts are not supported",
	} {
		if !strings.Contains(got[id], want) {
			t.Errorf("response %s lacks %q: %.400s", id, want, got[id])
		}
	}
	if strings.Contains(got["2"], `"isError"`) {
		t.Errorf("search failed: %s", got["2"])
	}
}

func TestUsage(t *testing.T) {
	bin := build(t)
	cmd := exec.Command(bin, "--nope")
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 || !strings.HasPrefix(string(out), "Usage: sharp-search") {
		t.Errorf("err = %v, output %q", err, out)
	}
}
