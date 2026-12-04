//go:build tools

// Keeps every dependency of the port in go.mod and go.sum, so that the parts can be built in
// parallel without touching them.
package main

import (
	_ "github.com/bogdanfinn/fhttp"
	_ "github.com/bogdanfinn/tls-client"
	_ "github.com/bogdanfinn/tls-client/profiles"
	_ "github.com/dop251/goja"
	_ "github.com/dop251/goja_nodejs/eventloop"
	_ "github.com/dop251/goja_nodejs/url"
	_ "github.com/modelcontextprotocol/go-sdk/mcp"
	_ "golang.org/x/net/html"
	_ "golang.org/x/net/html/charset"
	_ "golang.org/x/sys/windows"
	_ "golang.org/x/text/encoding"
)
