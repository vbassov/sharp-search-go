package challenge

import (
	_ "embed"
	"encoding/json"
	"runtime/metrics"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja_nodejs/eventloop"
	"github.com/dop251/goja_nodejs/url"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

//go:embed env.js
var envJS string

//go:embed dom.js
var domJS string

const (
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	// maxDepth is the deepest nesting the page may have. Browsers stop at 512 as well.
	maxDepth = 512
	// maxCallStack is the deepest JavaScript recursion.
	maxCallStack = 10000
)

// solver holds the state of one run: the first navigation the scripts asked for.
type solver struct {
	start time.Time
	once  sync.Once
	step  *Step
	done  chan struct{} // closed when the first navigation has been captured
}

// solve runs the page's scripts in a new JavaScript runtime and returns the first navigation they
// trigger, or nil if there is none within wait or if the scripts misbehave.
func solve(address, page string, wait time.Duration) *Step {
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		// The parser gives up on pages that nest elements more than 512 deep. The scripts may still
		// be worth running, on a page that has nothing else.
		if root, err = html.Parse(strings.NewReader(scriptsOnly(page))); err != nil {
			return nil
		}
	}
	tree := marshalTree(convert(root, 0))

	s := &solver{start: time.Now(), done: make(chan struct{})}
	loop := eventloop.NewEventLoop(eventloop.EnableConsole(false))
	var vm *goja.Runtime
	ready := make(chan struct{})
	idle := make(chan struct{})
	go func() {
		defer close(idle)
		// A panic in a native function must not take the process down: the page just has no answer.
		defer func() { _ = recover() }()
		loop.Run(func(r *goja.Runtime) {
			vm = r
			close(ready)
			s.setup(r, address, tree)
		})
	}()
	stop := func() {
		select {
		case <-ready:
			vm.Interrupt("stop")
		default:
		}
		loop.StopNoWait()
	}
	result := func() *Step {
		select {
		case <-s.done:
			return s.step
		default:
			return nil
		}
	}

	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			stop()
			return s.step
		case <-idle:
			return result()
		case <-deadline.C:
			stop()
			return result()
		case <-tick.C:
			if heapWatchdog && heapBytes() > heapSoftCap {
				stop()
				return result()
			}
		}
	}
}

func heapBytes() uint64 {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return sample[0].Value.Uint64()
}

// setup builds the runtime on the loop's goroutine and starts the page.
func (s *solver) setup(r *goja.Runtime, address string, tree []byte) {
	r.SetMaxCallStackSize(maxCallStack)
	url.Enable(r)
	// The scripts get no module loader.
	_ = r.GlobalObject().Delete("require")

	g := r.NewObject()
	_ = g.Set("tree", string(tree))
	_ = g.Set("url", address)
	_ = g.Set("ua", userAgent)
	natives := map[string]func(goja.FunctionCall) goja.Value{
		"now": func(goja.FunctionCall) goja.Value {
			return r.ToValue(float64(time.Since(s.start).Microseconds()) / 1000)
		},
		"navigate":  s.navigate,
		"runScript": func(c goja.FunctionCall) goja.Value { return runScript(r, c) },
		"parseFragment": func(c goja.FunctionCall) goja.Value {
			return r.ToValue(parseFragment(c.Argument(0).String(), c.Argument(1).String()))
		},
		"parseDocument": func(c goja.FunctionCall) goja.Value { return r.ToValue(parseDocument(c.Argument(0).String())) },
		"resolve": func(c goja.FunctionCall) goja.Value {
			return resolve(r, c.Argument(0).String(), c.Argument(1).String())
		},
		"b64enc": func(c goja.FunctionCall) goja.Value { return b64enc(r, c.Argument(0).String()) },
		"b64dec": func(c goja.FunctionCall) goja.Value { return b64dec(r, c.Argument(0).String()) },
		"utf8encode": func(c goja.FunctionCall) goja.Value {
			return r.ToValue(r.NewArrayBuffer([]byte(c.Argument(0).String())))
		},
		"decode": func(c goja.FunctionCall) goja.Value { return decode(r, c) },
		"digest": func(c goja.FunctionCall) goja.Value { return digest(r, c) },
		"random": func(c goja.FunctionCall) goja.Value { return random(r, c.Argument(0).ToInteger()) },
	}
	for name, fn := range natives {
		_ = g.Set(name, fn)
	}
	_ = r.Set("__go", g)

	for _, src := range []struct{ name, code string }{{"env.js", envJS}, {"dom.js", domJS}} {
		if _, err := r.RunScript(src.name, src.code); err != nil {
			return
		}
	}
	// The page cannot reach the natives: the shim kept its own reference.
	_ = r.GlobalObject().Delete("__go")
	if boot, ok := goja.AssertFunction(g.Get("boot")); ok {
		_, _ = boot(goja.Undefined())
	}
}

// navigate records the first navigation. Later ones are ignored.
func (s *solver) navigate(call goja.FunctionCall) goja.Value {
	method := strings.ToUpper(call.Argument(0).String())
	target := call.Argument(1).String()
	if i := strings.IndexByte(target, '#'); i >= 0 {
		target = target[:i]
	}
	step := &Step{Method: method, URL: target, Cookie: call.Argument(4).String()}
	if method != "GET" && method != "HEAD" {
		if v := call.Argument(2); !goja.IsNull(v) && !goja.IsUndefined(v) {
			step.Body = v.String()
		}
		if v := call.Argument(3); !goja.IsNull(v) && !goja.IsUndefined(v) {
			step.Type = v.String()
		}
	}
	s.once.Do(func() {
		s.step = step
		close(s.done)
	})
	return goja.Undefined()
}

// runScript runs a classic script in the global scope. Errors are the page's problem, as in a
// browser: they are not reported and the next script runs.
func runScript(r *goja.Runtime, call goja.FunctionCall) goja.Value {
	_, _ = r.RunScript("page.js", call.Argument(0).String())
	return goja.Undefined()
}

// ---- parsing

type jnode struct {
	N int         `json:"n"`
	T string      `json:"t,omitempty"`
	V string      `json:"v,omitempty"`
	A [][2]string `json:"a,omitempty"`
	C []*jnode    `json:"c,omitempty"`
}

// convert turns the parser's tree into the form dom.js reads.
func convert(n *html.Node, depth int) *jnode {
	var j *jnode
	switch n.Type {
	case html.DocumentNode:
		j = &jnode{N: 9}
	case html.ElementNode:
		j = &jnode{N: 1, T: n.Data}
		for _, a := range n.Attr {
			key := a.Key
			if a.Namespace != "" {
				key = a.Namespace + ":" + key
			}
			j.A = append(j.A, [2]string{key, a.Val})
		}
	case html.TextNode:
		return &jnode{N: 3, V: n.Data}
	case html.CommentNode:
		return &jnode{N: 8, V: n.Data}
	case html.DoctypeNode:
		return &jnode{N: 10, V: n.Data}
	default:
		return nil
	}
	if depth < maxDepth {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if k := convert(c, depth+1); k != nil {
				j.C = append(j.C, k)
			}
		}
	}
	return j
}

// scriptsOnly returns a page made of the inline scripts of page.
func scriptsOnly(page string) string {
	var out strings.Builder
	z := html.NewTokenizer(strings.NewReader(page))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return out.String()
		case html.StartTagToken:
			name, hasAttr := z.TagName()
			if string(name) != "script" {
				continue
			}
			src := false
			for hasAttr {
				var key, val []byte
				key, val, hasAttr = z.TagAttr()
				_ = val
				if string(key) == "src" {
					src = true
				}
			}
			if z.Next() == html.TextToken && !src {
				out.WriteString("<script>" + string(z.Text()) + "</script>")
			}
		}
	}
}

func marshalTree(j *jnode) []byte {
	b, err := json.Marshal(j)
	if err != nil {
		return []byte(`{"n":9}`)
	}
	return b
}

func parseDocument(page string) string {
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return `{"n":9}`
	}
	return string(marshalTree(convert(root, 0)))
}

// parseFragment parses page as the children of an element called context (innerHTML).
func parseFragment(page, context string) string {
	ctx := &html.Node{Type: html.ElementNode, Data: context, DataAtom: atom.Lookup([]byte(context))}
	nodes, err := html.ParseFragment(strings.NewReader(page), ctx)
	if err != nil {
		return "[]"
	}
	list := make([]*jnode, 0, len(nodes))
	for _, n := range nodes {
		if j := convert(n, 1); j != nil {
			list = append(list, j)
		}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "[]"
	}
	return string(b)
}
