package markdown

import "strings"

// A port of the parts of Python's urllib.parse that render uses: urljoin and urldefrag. net/url
// is stricter (it rejects some addresses that Python takes) and cleans paths differently, so the
// output of the old fetch.py is only reproduced by following the Python code.

var (
	usesRelative = setOf("", "ftp", "http", "gopher", "nntp", "imap", "wais", "file", "https", "shttp", "mms", "prospero", "rtsp", "rtspu", "sftp", "svn", "svn+ssh", "ws", "wss")
	usesNetloc   = setOf("", "ftp", "http", "gopher", "nntp", "telnet", "imap", "wais", "file", "mms", "https", "shttp", "snews", "prospero", "rtsp", "rtspu", "rsync", "svn", "svn+ssh", "sftp", "nfs", "git", "git+ssh", "ws", "wss")
	usesParams   = setOf("", "ftp", "hdl", "prospero", "http", "imap", "https", "shttp", "rtsp", "rtspu", "sip", "sips", "mms", "sftp", "tel")
)

func setOf(items ...string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[item] = true
	}
	return set
}

type parsedURL struct {
	scheme, netloc, path, params, query, fragment string
}

var removedFromURL = strings.NewReplacer("\t", "", "\r", "", "\n", "")

// urlParse is urlparse(url, scheme). ok is false where Python raises ValueError.
func urlParse(url, scheme string) (u parsedURL, ok bool) {
	url = strings.TrimLeftFunc(url, func(r rune) bool { return r <= 0x20 })
	url = removedFromURL.Replace(url)
	u.scheme = scheme
	if i := strings.IndexByte(url, ':'); i > 0 && isASCIILetter(url[0]) && allSchemeChars(url[:i]) {
		u.scheme, url = strings.ToLower(url[:i]), url[i+1:]
	}
	if strings.HasPrefix(url, "//") {
		end := len(url)
		if i := strings.IndexAny(url[2:], "/?#"); i >= 0 {
			end = i + 2
		}
		u.netloc, url = url[2:end], url[end:]
		if strings.Contains(u.netloc, "[") != strings.Contains(u.netloc, "]") {
			return u, false
		}
	}
	if i := strings.IndexByte(url, '#'); i >= 0 {
		url, u.fragment = url[:i], url[i+1:]
	}
	if i := strings.IndexByte(url, '?'); i >= 0 {
		url, u.query = url[:i], url[i+1:]
	}
	if usesParams[u.scheme] && strings.Contains(url, ";") {
		slash := strings.LastIndexByte(url, '/')
		i := strings.IndexByte(url[max(slash, 0):], ';')
		if i >= 0 {
			i += max(slash, 0)
		}
		if i >= 0 {
			url, u.params = url[:i], url[i+1:]
		}
	}
	u.path = url
	return u, true
}

func isASCIILetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func allSchemeChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isASCIILetter(c) && !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

// unparse is urlunparse.
func (u parsedURL) unparse() string {
	url := u.path
	if u.params != "" {
		url += ";" + u.params
	}
	if u.netloc != "" || (u.scheme != "" && usesNetloc[u.scheme] && !strings.HasPrefix(url, "//")) {
		if url != "" && url[0] != '/' {
			url = "/" + url
		}
		url = "//" + u.netloc + url
	}
	if u.scheme != "" {
		url = u.scheme + ":" + url
	}
	if u.query != "" {
		url += "?" + u.query
	}
	if u.fragment != "" {
		url += "#" + u.fragment
	}
	return url
}

// urlJoin is urljoin(base, url). ok is false where Python raises ValueError.
func urlJoin(base, url string) (joined string, ok bool) {
	if base == "" {
		return url, true
	}
	if url == "" {
		return base, true
	}
	b, ok := urlParse(base, "")
	if !ok {
		return "", false
	}
	u, ok := urlParse(url, b.scheme)
	if !ok {
		return "", false
	}
	if u.scheme != b.scheme || !usesRelative[u.scheme] {
		return url, true
	}
	if usesNetloc[u.scheme] {
		if u.netloc != "" {
			return u.unparse(), true
		}
		u.netloc = b.netloc
	}
	if u.path == "" && u.params == "" {
		u.path, u.params = b.path, b.params
		if u.query == "" {
			u.query = b.query
		}
		return u.unparse(), true
	}

	baseParts := strings.Split(b.path, "/")
	if baseParts[len(baseParts)-1] != "" {
		baseParts = baseParts[:len(baseParts)-1]
	}
	var segments []string
	if strings.HasPrefix(u.path, "/") {
		segments = strings.Split(u.path, "/")
	} else {
		segments = append(baseParts, strings.Split(u.path, "/")...)
		// Drop the empty segments in the middle, which would make redundant slashes.
		kept := []string{segments[0]}
		if len(segments) > 1 {
			for _, segment := range segments[1 : len(segments)-1] {
				if segment != "" {
					kept = append(kept, segment)
				}
			}
			kept = append(kept, segments[len(segments)-1])
		}
		segments = kept
	}

	var resolved []string
	for _, segment := range segments {
		switch segment {
		case "..":
			if len(resolved) > 0 {
				resolved = resolved[:len(resolved)-1]
			}
		case ".":
		default:
			resolved = append(resolved, segment)
		}
	}
	if last := segments[len(segments)-1]; last == "." || last == ".." {
		resolved = append(resolved, "")
	}
	u.path = strings.Join(resolved, "/")
	if u.path == "" {
		u.path = "/"
	}
	return u.unparse(), true
}

// urlDefrag is urldefrag(url)[0]. An address that Python can't parse is returned as it is.
func urlDefrag(url string) string {
	if !strings.Contains(url, "#") {
		return url
	}
	u, ok := urlParse(url, "")
	if !ok {
		return url
	}
	u.fragment = ""
	return u.unparse()
}
