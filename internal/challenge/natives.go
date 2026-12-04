package challenge

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"hash"
	neturl "net/url"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dop251/goja"
)

// maxRandom is the most bytes crypto.getRandomValues asks for, plus a margin for randomUUID.
const maxRandom = 1 << 20

func bytesArg(v goja.Value) []byte {
	switch b := v.Export().(type) {
	case goja.ArrayBuffer:
		return b.Bytes()
	case []byte:
		return b
	}
	return nil
}

// resolve resolves a URL reference against a base URL. It returns null if either is not valid.
func resolve(r *goja.Runtime, ref, base string) goja.Value {
	b, err := neturl.Parse(base)
	if err != nil || !b.IsAbs() {
		return goja.Null()
	}
	// The URL standard drops tabs and newlines and trims control characters and spaces at the ends.
	ref = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(strings.Trim(ref, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f "))
	if i := strings.IndexAny(ref, "?#"); i >= 0 {
		ref = strings.ReplaceAll(ref[:i], `\`, "/") + ref[i:]
	} else {
		ref = strings.ReplaceAll(ref, `\`, "/")
	}
	u, err := b.Parse(ref)
	if err != nil {
		return goja.Null()
	}
	return r.ToValue(u.String())
}

// b64enc is btoa: every character must fit in one byte. It returns null if one does not.
func b64enc(r *goja.Runtime, s string) goja.Value {
	raw := make([]byte, 0, len(s))
	for _, c := range s {
		if c > 255 {
			return goja.Null()
		}
		raw = append(raw, byte(c))
	}
	return r.ToValue(base64.StdEncoding.EncodeToString(raw))
}

// b64dec is atob (the forgiving-base64 decode of the HTML standard). It returns null if the input
// is not valid, and a string with one character per byte otherwise.
func b64dec(r *goja.Runtime, s string) goja.Value {
	var clean strings.Builder
	for _, c := range s {
		switch c {
		case ' ', '\t', '\n', '\f', '\r':
		default:
			clean.WriteRune(c)
		}
	}
	data := clean.String()
	if len(data)%4 == 0 {
		data = strings.TrimSuffix(strings.TrimSuffix(data, "="), "=")
	}
	if len(data)%4 == 1 || strings.ContainsAny(data, "=") {
		return goja.Null()
	}
	raw, err := base64.RawStdEncoding.DecodeString(data)
	if err != nil {
		return goja.Null()
	}
	out := make([]rune, len(raw))
	for i, b := range raw {
		out[i] = rune(b)
	}
	return r.ToValue(string(out))
}

// decode is TextDecoder.decode(buffer, encoding, fatal, ignoreBOM). It returns null when fatal is
// set and the bytes are not valid.
func decode(r *goja.Runtime, c goja.FunctionCall) goja.Value {
	raw := bytesArg(c.Argument(0))
	encoding := c.Argument(1).String()
	fatal := c.Argument(2).ToBoolean()
	ignoreBOM := c.Argument(3).ToBoolean()
	switch encoding {
	case "windows-1252":
		out := make([]rune, len(raw))
		for i, b := range raw {
			out[i] = rune(b)
		}
		return r.ToValue(string(out))
	case "utf-16le":
		if !ignoreBOM && len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
			raw = raw[2:]
		}
		if len(raw)%2 == 1 && fatal {
			return goja.Null()
		}
		units := make([]uint16, len(raw)/2)
		for i := range units {
			units[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
		}
		return r.ToValue(string(utf16.Decode(units)))
	}
	if !ignoreBOM && len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		raw = raw[3:]
	}
	if !utf8.Valid(raw) {
		if fatal {
			return goja.Null()
		}
		return r.ToValue(strings.ToValidUTF8(string(raw), "�"))
	}
	return r.ToValue(string(raw))
}

// digest is crypto.subtle.digest(algorithm, bytes). It returns null for an unknown algorithm.
func digest(r *goja.Runtime, c goja.FunctionCall) goja.Value {
	var h hash.Hash
	switch strings.ToUpper(c.Argument(0).String()) {
	case "SHA-1":
		h = sha1.New()
	case "SHA-256":
		h = sha256.New()
	case "SHA-384":
		h = sha512.New384()
	case "SHA-512":
		h = sha512.New()
	default:
		return goja.Null()
	}
	h.Write(bytesArg(c.Argument(1)))
	return r.ToValue(r.NewArrayBuffer(h.Sum(nil)))
}

// random returns n random bytes as an ArrayBuffer.
func random(r *goja.Runtime, n int64) goja.Value {
	if n < 0 || n > maxRandom {
		n = 0
	}
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return r.ToValue(r.NewArrayBuffer(b))
}
