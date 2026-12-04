package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// savedMaxAge is how long a saved page stays in the folder. Older ones are deleted when the server starts.
const savedMaxAge = 24 * time.Hour

// savedName matches the files this package writes, and only them.
var savedName = regexp.MustCompile(`^[a-z0-9.-]+-[0-9a-f]{10}\.md$`)

// savePage writes the whole page to dir, and returns the path of the file. The name is the host and a
// hash of key, so the same view of the same page always goes to the same file.
func savePage(dir, key, address string, p *page) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(key))
	path := filepath.Join(dir, savedHost(address)+"-"+hex.EncodeToString(sum[:])[:10]+".md")

	head := ""
	if p.title != "" {
		head = "# " + p.title + "\n"
	}
	content := head + p.url + "\n\n" + string(p.text) + "\n"

	// Write a temporary file and rename it, so that a reader never sees half a page.
	tmp, err := os.CreateTemp(dir, ".saving-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.WriteString(content)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		if werr != nil {
			return "", werr
		}
		return "", cerr
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return path, nil
}

// savedHost is the host of address as a file name part.
func savedHost(address string) string {
	host := "page"
	if u, err := url.Parse(address); err == nil && u.Hostname() != "" {
		host = strings.ToLower(u.Hostname())
	}
	var b strings.Builder
	for _, r := range host {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	name := b.String()
	if len(name) > 60 {
		name = name[:60]
	}
	return name
}

// removeOldPages deletes the files that savePage wrote more than maxAge ago, and nothing else.
func removeOldPages(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !savedName.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > maxAge {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
