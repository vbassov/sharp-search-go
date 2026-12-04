"""Builds the binary fixtures, cases.json and the expected output for internal/markdown/testdata,
by running the original Python functions of sharp-search-rustxng/src/fetch.py.

Run: uv run --with lxml --with curl_cffi python gen.py
"""

import json
import sys
import types
from pathlib import Path
from urllib.parse import urldefrag, urljoin

SRC = r"C:\Users\vbassov\Documents\Repositories\sharp-search-rustxng\src"
OUT = Path(r"C:\Users\vbassov\Documents\Repositories\sharp-search-go\internal\markdown\testdata")

sys.path.insert(0, SRC)
try:
    import curl_cffi  # noqa: F401
except ImportError:
    stub = types.ModuleType("curl_cffi")
    stub.CurlOpt = object
    stub.requests = types.SimpleNamespace()
    wrapper = types.ModuleType("curl_cffi._wrapper")
    wrapper.ffi = wrapper.lib = None
    sys.modules["curl_cffi"] = stub
    sys.modules["curl_cffi._wrapper"] = wrapper

import fetch  # noqa: E402

try:
    from curl_cffi.requests import Response

    charset_encoding = Response.charset_encoding.fget
except Exception:
    import re

    def charset_encoding(self):
        content_type = self.headers.get("Content-Type")
        if content_type:
            match = re.search(r"charset\s*=\s*[\"']?([\w-]+)[\"']?", content_type, re.I)
            return match.group(1) if match else None
        return None


class Fake:
    def __init__(self, content_type):
        self.headers = {"Content-Type": content_type} if content_type else {}

    @property
    def charset_encoding(self):
        return charset_encoding(self)


# Binary fixtures: name -> (bytes, content type).
LATIN1 = "<html><head><title>Café Zürich</title></head><body><h1>Crème brûlée</h1><p>niño, Ünï, ½ ¼ £ © « » ÿ</p><a href=\"/café\">lien café</a><pre>  été\n  à</pre></body></html>"
binary = {
    "latin1_header": (LATIN1.encode("latin-1"), "text/html; charset=ISO-8859-1"),
    "latin1_meta": (
        LATIN1.replace("<head>", '<head><meta http-equiv="Content-Type" content="text/html; charset=iso-8859-1">').encode("latin-1"),
        "text/html",
    ),
    "latin1_meta_short": (LATIN1.replace("<head>", '<head><meta charset="latin1">').encode("latin-1"), "text/html"),
    "latin1_nometa": (LATIN1.encode("latin-1"), "text/html"),
    "cp1252_header": (
        "<html><head><title>Prix \u20ac</title></head><body><p>\u201cQuoted\u201d \u2013 dash \u2026 \u2018x\u2019 \u20ac5</p></body></html>".encode("cp1252"),
        "text/html; charset=windows-1252",
    ),
    "latin2_header": (
        "<html><head><title>Zażółć</title></head><body><p>Zażółć gęślą jaźń, ŁÓDŹ</p></body></html>".encode("iso8859-2"),
        "text/html; charset=iso-8859-2",
    ),
    "sjis_header": (
        "<html><head><title>日本語のタイトル</title></head><body><p>日本語のテキストです。漢字とひらがなとカタカナ。</p></body></html>".encode("shift_jis"),
        "text/html; charset=Shift_JIS",
    ),
    "utf8_cut_2": (
        "<html><head><title>Cut</title></head><body><p>First</p><p>Check ✓".encode()[:-1],
        "text/html",
    ),
    "utf8_cut_4": (
        "<html><head><title>Cut</title></head><body><p>First</p><p>Party 🎉".encode()[:-1],
        "text/html",
    ),
    "utf8_cut_1": (
        "<html><head><title>Cut</title></head><body><p>First</p><p>Caf é".encode()[:-1],
        "text/html",
    ),
    "utf8_invalid_header": (
        b"<html><body><p>a\xe2\x82Ab \xffc \xc0\x80 d \xed\xa0\x80 e \xf0\x9f\x8eX f \xe2\x82</p></body></html>",
        "text/html; charset=utf-8",
    ),
    "utf8_invalid_nohint": (
        b"<html><body><p>caf\xe9 \xe2A broken \xc3\xa9 \xff</p></body></html>",
        "text/html",
    ),
    "utf8_bom": (b"\xef\xbb\xbf" + "<html><head><title>Bom ✓</title></head><body><p>Texte accentué ✓</p></body></html>".encode(), "text/html"),
    "utf8_bom_header": (b"\xef\xbb\xbf" + "<html><head><title>Bom ✓</title></head><body><p>Texte accentué ✓</p></body></html>".encode(), "text/html; charset=utf-8"),
    "bogus_charset": ("<html><body><p>Unknown charset name, UTF-8 body ✓ é</p></body></html>".encode(), "text/html; charset=bogus-9"),
    "quoted_charset": ('<html><body><p>Quoted charset ✓ é</p></body></html>'.encode(), 'text/html; charset="UTF-8"'),
    "no_content_type": ("<html><body><p>No header ✓ é</p></body></html>".encode(), None),
}
for name, (data, _) in binary.items():
    (OUT / f"{name}.html").write_bytes(data)

# Text fixtures already in testdata, with the base address and Content-Type each is fetched with.
plain = {
    "elements": "https://site.test/",
    "dropped": "https://site.test/",
    "roles": "https://site.test/",
    "hidden": "https://site.test/",
    "headings": "https://site.test/",
    "lists": "https://site.test/",
    "pre": "https://site.test/",
    "tables": "https://site.test/",
    "links": "https://site.test/page",
    "main_big": "https://site.test/",
    "main_small": "https://site.test/",
    "main_two": "https://site.test/",
    "article_only": "https://site.test/",
    "main_hidden": "https://site.test/",
    "react_rc": "https://site.test/",
    "react_rs": "https://site.test/",
    "react_nested": "https://site.test/",
    "react_start": "https://site.test/",
    "templates": "https://site.test/",
    "after_html": "https://site.test/",
    "whitespace": "https://site.test/",
    "fragment": "https://site.test/",
    "form": "https://site.test/",
    "only_scripts": "https://site.test/",
    "unicode": "https://site.test/",
}
cases = []
for name, base in plain.items():
    kind = "text/html; charset=utf-8" if name in ("unicode", "elements") else "text/html"
    cases.append({"name": name, "base": base, "contentType": kind})
for name, (_, kind) in binary.items():
    cases.append({"name": name, "base": "https://site.test/dir/page.html?x=1", "contentType": kind or ""})
# The same page, resolved against other base addresses.
cases.append({"name": "links", "label": "links_deep", "base": "https://site.test/a/b/c/page.html?x=1#frag", "contentType": "text/html"})
cases.append({"name": "links", "label": "links_root", "base": "http://site.test", "contentType": "text/html"})
cases.append({"name": "links", "label": "links_other_page", "base": "https://site.test/other", "contentType": "text/html"})
cases.append({"name": "react_rc", "label": "react_rc_no_charset_hint", "base": "https://site.test/", "contentType": ""})

# Small snippets of messy HTML. The ones where lxml and the HTML5 parser disagree on the tree are
# not compared: the test lists what the Go version gives instead (known_differences.json).
import snippets  # noqa: E402

KNOWN = {"table_text", "entities_loose", "textarea_pre", "a_block_in_p", "null_char", "only_comment"}
known = []
for result in snippets.run(OUT):
    name = result["name"]
    if name in KNOWN:
        known.append({"file": f"snip_{name}.html", "base": "https://site.test/p/q", "python": {k: v for k, v in result.items() if k != "name"}})
    else:
        cases.append({"name": f"snip_{name}", "base": "https://site.test/p/q", "contentType": "text/html"})
(OUT / "known_differences.json").write_text(json.dumps(known, ensure_ascii=False, indent=1) + "\n", encoding="utf-8", newline="\n")

for case in cases:
    label = case.get("label", case["name"])
    body = (OUT / f"{case['name']}.html").read_bytes()
    charset = fetch.charset_of(Fake(case["contentType"] or None), body)
    title, text = fetch.page_text(body, case["base"], charset)
    try:
        count = fetch.links(body)
    except Exception as error:  # an empty document
        count = -1
    expected = {"charset": charset, "title": title, "text": text, "links": count}
    (OUT / f"{label}.expected.json").write_text(json.dumps(expected, ensure_ascii=False, indent=1) + "\n", encoding="utf-8", newline="\n")
    case["file"] = f"{case['name']}.html"
    case["label"] = label
    case.pop("name")

(OUT / "cases.json").write_text(json.dumps(cases, ensure_ascii=False, indent=1) + "\n", encoding="utf-8", newline="\n")

# urljoin and urldefrag.
bases = [
    "https://site.test/",
    "https://site.test/page",
    "https://site.test/dir/page.html?x=1#frag",
    "https://site.test/a/b/c/",
    "http://site.test",
    "https://user:pw@site.test:8443/p;a=1/q;b=2?z=3",
    "https://site.test/dir/",
    "https://site.test/a//b/c",
    "https://[::1]:8080/x",
    "",
]
hrefs = [
    "", "/", "x", "/x", "./x", "../x", "../../x", "../../../../x", "x/", "x/../y", "x/./y/.", "x/..", "..", ".", "./", "../",
    "?q=1", "?", "#f", "#", "/p#f", "x#f", "x?q#f", "//other.test/p", "//other.test", "//", "///x", "http://other.test/a/../b",
    "HTTP://Other.Test/A", "https://other.test", "https://other.test?q", "https://other.test#f", "https://other.test:99/x;p?q#f",
    "mailto:a@b.c", "tel:+1", "javascript:void(0)", "ftp://f.test/x", "data:text/plain,hi", "file:///etc/x", "ws://s.test/x", "about:blank",
    " /spaced ", "\t/x\n", "/a b", "/a%20b", "/café", "/日本語?q=значение", "http:other", "http:/other", "http://", "http:///x",
    "x;a=1", "/x;a=1/y;b=2", "x/y;z", ";p", "a:b", "1a:b", "+a:b", "a+b:c", "ht tp://x", "http://[::1]/x", "http://[bad/x", "http://bad]/x",
    "http://a.test/x#y#z", "http://a.test/x?y?z", "/x?y#z?w", "//a.test:80/", "http://a.test/%7Efoo", "x\x00y", "\x01/x",
    "http://a.test/a\\b", "\\\\a.test\\b", "/./a/../../b", "a//b", "//a.test//b", "/a/b/..", "/a/b/.", "x/y/../../..",
]
joins = []
for base in bases:
    for href in hrefs:
        try:
            joined = urljoin(base, href)
        except ValueError:
            joined = None
        try:
            defrag = urldefrag(href)[0]
        except ValueError:
            defrag = None
        joins.append({"base": base, "href": href, "joined": joined, "defrag": defrag})
(OUT / "urljoin.json").write_text(json.dumps(joins, ensure_ascii=False, indent=1) + "\n", encoding="utf-8", newline="\n")
print(len(cases), "cases,", len(joins), "joins")
