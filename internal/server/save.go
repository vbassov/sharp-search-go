package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

// saveAs writes the whole text of the page to the file that save_to names, and returns its path. See
// resolveSaveTo for what save_to may be. It never replaces a file.
func (a *app) saveAs(name string, p *page) (string, error) {
	path, err := resolveSaveTo(a.saveDir, name)
	if err != nil {
		return "", err
	}
	head := ""
	if p.title != "" {
		head = "# " + p.title + "\n"
	}
	// The agent chose the place, so the folders on the way are made if they are missing.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	// O_EXCL: the file must not exist, not even as a link. Nothing the agent saves replaces a file.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return "", errors.New("that file already exists; use another name")
		}
		return "", err
	}
	_, werr := f.WriteString(head + p.url + "\n\n" + string(p.text) + "\n")
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(path)
		return "", werr
	}
	return path, nil
}

// resolveSaveTo turns the save_to of the agent into the file to write. The agent decides: a full path
// is used as it is, and anything else is a name (or a path) inside the save folder. A name with no
// extension gets ".md". Nothing else is checked: the agent may save wherever the user can write.
func resolveSaveTo(saveDir, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("the file name is empty")
	}
	if filepath.IsAbs(name) {
		return withExtension(filepath.Clean(name)), nil
	}
	if saveDir == "" {
		return "", errors.New("this server has no save folder: give a full path")
	}
	return withExtension(filepath.Join(mustAbs(saveDir), name)), nil
}

// withExtension adds ".md" to a path whose file name has no extension.
func withExtension(path string) string {
	if filepath.Ext(path) == "" {
		return path + ".md"
	}
	return path
}

// mustAbs is filepath.Abs, or the path as it is if that fails.
func mustAbs(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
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
