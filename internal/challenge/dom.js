// A small DOM for running bot-check scripts offline: events, nodes, selectors, forms, cookies,
// location and the first-navigation capture. env.js is loaded first. go is the Go side (natives).
(function (global, go) {
  "use strict";
  var hasOwn = Object.prototype.hasOwnProperty;
  var slice = Array.prototype.slice;
  var reportError = go.reportError;
  var bytesOf = go.bytesOf;

  function hide(o, k, v) {
    Object.defineProperty(o, k, { value: v, writable: true, configurable: true, enumerable: false });
    return v;
  }
  function expose(k, v) { return hide(global, k, v); }
  function inherit(Child, Parent) {
    Child.prototype = Object.create(Parent.prototype, { constructor: { value: Child, writable: true, configurable: true } });
  }
  function def(proto, name, get, set) {
    Object.defineProperty(proto, name, { get: get, set: set, configurable: true, enumerable: true });
  }
  function methods(proto, map) {
    Object.keys(map).forEach(function (k) { hide(proto, k, map[k]); });
  }
  function reflect(proto, prop, attr) {
    attr = attr || prop.toLowerCase();
    def(proto, prop, function () { var v = this._attrs[attr]; return v === undefined ? "" : v; },
      function (v) { this.setAttribute(attr, v); });
  }
  function reflectBool(proto, prop, attr) {
    attr = attr || prop.toLowerCase();
    def(proto, prop, function () { return this._attrs[attr] !== undefined; },
      function (v) { if (v) this.setAttribute(attr, ""); else this.removeAttribute(attr); });
  }
  function reflectInt(proto, prop, dflt, attr) {
    attr = attr || prop.toLowerCase();
    def(proto, prop, function () { var n = parseInt(this._attrs[attr], 10); return isNaN(n) ? dflt : n; },
      function (v) { this.setAttribute(attr, parseInt(v, 10) || 0); });
  }
  function noop() {}
  function kebab(p) {
    if (p === "cssFloat") return "float";
    return p.replace(/[A-Z]/g, function (m) { return "-" + m.toLowerCase(); }).replace(/^webkit-/, "-webkit-").replace(/^moz-/, "-moz-").replace(/^ms-/, "-ms-");
  }
  function textOf(v) { return v === null || v === undefined ? "" : String(v); }

  // ======================================================================== events
  function Event(type, init) {
    if (arguments.length === 0) throw new TypeError("Failed to construct 'Event': 1 argument required, but only 0 present.");
    init = init || {};
    this.type = String(type);
    this.bubbles = !!init.bubbles;
    this.cancelable = !!init.cancelable;
    this.composed = !!init.composed;
    this.defaultPrevented = false;
    this.returnValue = true;
    this.cancelBubble = false;
    this.target = null;
    this.srcElement = null;
    this.currentTarget = null;
    this.eventPhase = 0;
    this.isTrusted = false;
    this.timeStamp = go.now();
  }
  methods(Event.prototype, {
    preventDefault: function () { if (this.cancelable) { this.defaultPrevented = true; this.returnValue = false; } },
    stopPropagation: function () { this._stop = true; this.cancelBubble = true; },
    stopImmediatePropagation: function () { this._stop = true; this._stopNow = true; },
    composedPath: function () { return this._path ? this._path.slice() : []; },
    initEvent: function (type, bubbles, cancelable) { this.type = String(type); this.bubbles = !!bubbles; this.cancelable = !!cancelable; }
  });
  Event.NONE = 0; Event.CAPTURING_PHASE = 1; Event.AT_TARGET = 2; Event.BUBBLING_PHASE = 3;
  expose("Event", Event);

  function defineEvent(name, defaults) {
    function E(type, init) {
      Event.call(this, type, init);
      init = init || {};
      for (var k in init) if (!(k in this)) this[k] = init[k];
      if (defaults) for (var d in defaults) if (this[d] === undefined) this[d] = defaults[d];
    }
    inherit(E, Event);
    expose(name, E);
    return E;
  }
  defineEvent("CustomEvent", { detail: null });
  defineEvent("UIEvent", { detail: 0, view: null });
  var mouseDefaults = { detail: 0, view: null, screenX: 0, screenY: 0, clientX: 0, clientY: 0, pageX: 0, pageY: 0, offsetX: 0, offsetY: 0,
    ctrlKey: false, shiftKey: false, altKey: false, metaKey: false, button: 0, buttons: 0, relatedTarget: null };
  var MouseEvent = defineEvent("MouseEvent", mouseDefaults);
  defineEvent("PointerEvent", mouseDefaults);
  defineEvent("WheelEvent", mouseDefaults);
  defineEvent("KeyboardEvent", { key: "", code: "", keyCode: 0, which: 0, charCode: 0, location: 0, repeat: false, ctrlKey: false, shiftKey: false, altKey: false, metaKey: false });
  defineEvent("FocusEvent", { relatedTarget: null });
  defineEvent("InputEvent", { data: null, inputType: "", isComposing: false });
  defineEvent("TouchEvent", { touches: [], targetTouches: [], changedTouches: [] });
  defineEvent("SubmitEvent", { submitter: null });
  defineEvent("MessageEvent", { data: null, origin: "", lastEventId: "", source: null, ports: [] });
  defineEvent("ErrorEvent", { message: "", filename: "", lineno: 0, colno: 0, error: null });
  defineEvent("PopStateEvent", { state: null });
  defineEvent("HashChangeEvent", { oldURL: "", newURL: "" });
  defineEvent("ProgressEvent", { lengthComputable: false, loaded: 0, total: 0 });
  defineEvent("PageTransitionEvent", { persisted: false });
  defineEvent("StorageEvent", { key: null, oldValue: null, newValue: null, url: "", storageArea: null });
  defineEvent("AnimationEvent", {});
  defineEvent("TransitionEvent", {});
  defineEvent("ClipboardEvent", { clipboardData: null });

  function EventTarget() {}
  function listenerList(t, type, create) {
    var all = t._ls;
    if (!all) { if (!create) return null; all = hide(t, "_ls", {}); }
    return all[type] || (create ? (all[type] = []) : null);
  }
  function removeListener(t, type, entry) {
    var l = listenerList(t, type, false);
    if (!l) return;
    var i = l.indexOf(entry);
    if (i >= 0) l.splice(i, 1);
  }
  methods(EventTarget.prototype, {
    addEventListener: function (type, fn, opts) {
      if (fn === null || fn === undefined) return;
      var capture = typeof opts === "boolean" ? opts : !!(opts && opts.capture);
      var once = !!(opts && typeof opts === "object" && opts.once);
      var l = listenerList(this, String(type), true);
      for (var i = 0; i < l.length; i++) if (l[i].fn === fn && l[i].capture === capture) return;
      l.push({ fn: fn, capture: capture, once: once });
    },
    removeEventListener: function (type, fn, opts) {
      var capture = typeof opts === "boolean" ? opts : !!(opts && opts.capture);
      var l = listenerList(this, String(type), false);
      if (!l) return;
      for (var i = 0; i < l.length; i++) if (l[i].fn === fn && l[i].capture === capture) { l.splice(i, 1); return; }
    },
    dispatchEvent: function (ev) { return dispatch(this, ev); }
  });
  expose("EventTarget", EventTarget);
  ["addEventListener", "removeEventListener", "dispatchEvent"].forEach(function (k) {
    expose(k, function (a, b, c) { return EventTarget.prototype[k].call(global, a, b, c); });
  });

  // Events that <body> handler attributes forward to the window.
  var WINDOW_FORWARDED = { load: 1, unload: 1, beforeunload: 1, pageshow: 1, pagehide: 1, resize: 1, scroll: 1, hashchange: 1, popstate: 1,
    focus: 1, blur: 1, error: 1, message: 1, online: 1, offline: 1, storage: 1 };
  var doc = null;

  function attrHandler(el, type) {
    var src = el._attrs && el._attrs["on" + type];
    if (typeof src !== "string") return null;
    var cache = el._ah || (el._ah = {});
    var c = cache[type];
    if (!c || c.src !== src) {
      var fn = null;
      try { fn = new Function("event", src); } catch (e) { fn = null; }
      c = cache[type] = { src: src, fn: fn };
    }
    return c.fn;
  }
  function handlerFor(node, type) {
    var h = node["on" + type];
    if (typeof h === "function") return h;
    if (node.nodeType === 1) return attrHandler(node, type);
    if (node === global && WINDOW_FORWARDED[type] === 1 && doc && doc.body) return attrHandler(doc.body, type);
    return null;
  }
  function parentOf(t) {
    if (t === global) return null;
    if (t.nodeType === 9) return t._isMain ? global : null;
    return t.parentNode || null;
  }
  function invoke(node, ev, phase) {
    ev.currentTarget = node;
    if (phase !== true) {
      var h = handlerFor(node, ev.type);
      if (h) {
        try {
          var r = h.call(node, ev);
          if (r === false && ev.type !== "error") ev.preventDefault();
        } catch (e) { reportError(e); }
      }
    }
    var l = listenerList(node, ev.type, false);
    if (!l) return;
    var arr = l.slice();
    for (var i = 0; i < arr.length; i++) {
      var e = arr[i];
      if (phase === true ? !e.capture : (phase === false && e.capture)) continue;
      if (l.indexOf(e) < 0) continue;
      if (e.once) removeListener(node, ev.type, e);
      try {
        if (typeof e.fn === "function") e.fn.call(node, ev);
        else if (e.fn && typeof e.fn.handleEvent === "function") e.fn.handleEvent(ev);
      } catch (err) { reportError(err); }
      if (ev._stopNow) break;
    }
  }
  function dispatch(target, ev) {
    if (!(ev instanceof Event)) throw new TypeError("Failed to execute 'dispatchEvent' on 'EventTarget': parameter 1 is not of type 'Event'.");
    ev.target = ev.srcElement = target;
    ev._stop = false;
    ev._stopNow = false;
    var path = [];
    for (var n = target; n; n = parentOf(n)) path.push(n);
    ev._path = path.slice();
    var i;
    ev.eventPhase = 1;
    for (i = path.length - 1; i > 0 && !ev._stop; i--) invoke(path[i], ev, true);
    if (!ev._stop) { ev.eventPhase = 2; invoke(target, ev, null); }
    if (ev.bubbles) {
      ev.eventPhase = 3;
      for (i = 1; i < path.length && !ev._stop; i++) invoke(path[i], ev, false);
    }
    ev.eventPhase = 0;
    ev.currentTarget = null;
    if (ev.type === "click" && !ev.defaultPrevented && target.nodeType === 1) activate(target);
    return !ev.defaultPrevented;
  }
  function fire(target, type, init) {
    return dispatch(target, new Event(type, init || { bubbles: true }));
  }

  // ======================================================================== URL, location, navigation
  var curHref = go.url;
  var navigated = false;

  // The URL class of the runtime resolves relative paths wrongly, so Go resolves the reference first.
  function tryURL(ref, base) {
    try {
      if (base !== undefined) {
        ref = go.resolve(String(ref), String(base));
        if (ref === null) return null;
      }
      return new URL(ref);
    } catch (e) { return null; }
  }
  function stripHash(u) { var i = u.indexOf("#"); return i < 0 ? u : u.slice(0, i); }

  // ---- cookies
  var jar = [];
  var cookieSeq = 0;
  function defaultCookiePath(href) {
    var u = tryURL(href), p = u ? u.pathname : "/";
    var i = p.lastIndexOf("/");
    return i <= 0 ? "/" : p.slice(0, i);
  }
  function setCookie(text) {
    var parts = String(text).split(";"), first = parts[0], eq = first.indexOf("=");
    var name = eq < 0 ? "" : first.slice(0, eq).trim();
    var value = (eq < 0 ? first : first.slice(eq + 1)).trim();
    if (!name && !value) return;
    var u = tryURL(curHref);
    if (!u) return;
    var c = { name: name, value: value, path: null, secure: false, exp: null, seq: ++cookieSeq };
    for (var i = 1; i < parts.length; i++) {
      var p = parts[i], j = p.indexOf("=");
      var k = (j < 0 ? p : p.slice(0, j)).trim().toLowerCase();
      var v = j < 0 ? "" : p.slice(j + 1).trim();
      if (k === "path") { if (v.charAt(0) === "/") c.path = v; }
      else if (k === "secure") c.secure = true;
      else if (k === "max-age") { var n = parseInt(v, 10); if (!isNaN(n)) c.exp = Date.now() + n * 1000; c.maxAge = true; }
      else if (k === "expires") { var t = Date.parse(v); if (!isNaN(t) && !c.maxAge) c.exp = t; }
      else if (k === "domain") {
        var d = v.replace(/^\./, "").toLowerCase();
        if (d && !(u.hostname === d || u.hostname.slice(-(d.length + 1)) === "." + d)) return;
      }
    }
    if (c.secure && u.protocol !== "https:") return;
    c.path = c.path || defaultCookiePath(curHref);
    for (var x = 0; x < jar.length; x++) {
      if (jar[x].name === name && jar[x].path === c.path) { c.seq = jar[x].seq; jar.splice(x, 1); break; }
    }
    if (c.exp !== null && c.exp <= Date.now()) return;
    jar.push(c);
  }
  function pathMatches(cookiePath, reqPath) {
    if (cookiePath === reqPath) return true;
    if (reqPath.slice(0, cookiePath.length) !== cookiePath) return false;
    return cookiePath.charAt(cookiePath.length - 1) === "/" || reqPath.charAt(cookiePath.length) === "/";
  }
  function cookieStringFor(href) {
    var u = tryURL(href);
    if (!u) return "";
    var now = Date.now();
    var list = jar.filter(function (c) {
      return (c.exp === null || c.exp > now) && (!c.secure || u.protocol === "https:") && pathMatches(c.path, u.pathname || "/");
    });
    list.sort(function (a, b) { return b.path.length - a.path.length || a.seq - b.seq; });
    return list.map(function (c) { return c.name ? c.name + "=" + c.value : c.value; }).join("; ");
  }

  // ---- first navigation
  function navigate(method, url, body, type) {
    if (navigated) return;
    if (!/^https?:/i.test(url)) return;
    navigated = true;
    go.navigate(method, url, body === undefined ? null : body, type === undefined ? null : type, cookieStringFor(url));
  }
  function baseHref() {
    if (doc && doc.documentElement) {
      var bases = descendants(doc.documentElement).filter(function (e) { return e.localName === "base" && e._attrs.href !== undefined; });
      if (bases.length) { var u = tryURL(bases[0]._attrs.href, curHref); if (u) return u.href; }
    }
    return curHref;
  }
  function gotoURL(ref) {
    ref = String(ref);
    if (/^\s*javascript:/i.test(ref)) return;
    var u = tryURL(ref.trim(), baseHref());
    if (!u) return;
    var abs = u.href, h = abs.indexOf("#");
    if (h >= 0 && abs.slice(0, h) === stripHash(curHref)) {
      var old = curHref;
      curHref = abs;
      if (old !== abs) {
        global.setTimeout(function () {
          dispatch(global, new global.HashChangeEvent("hashchange", { oldURL: old, newURL: abs, bubbles: false }));
        }, 0);
      }
      return;
    }
    navigate("GET", abs);
  }

  function Location() {}
  var loc = new Location();
  ["protocol", "host", "hostname", "port", "pathname", "search", "hash"].forEach(function (k) {
    def(Location.prototype, k, function () { var u = tryURL(curHref); return u ? u[k] : ""; }, function (v) {
      var u = tryURL(curHref);
      if (!u) return;
      u[k] = v;
      gotoURL(u.href);
    });
  });
  def(Location.prototype, "origin", function () { var u = tryURL(curHref); return u ? u.origin : "null"; });
  def(Location.prototype, "href", function () { return curHref; }, function (v) { gotoURL(v); });
  def(Location.prototype, "ancestorOrigins", function () { return []; });
  methods(Location.prototype, {
    assign: function (v) { gotoURL(v); },
    replace: function (v) { gotoURL(v); },
    reload: function () { navigate("GET", stripHash(curHref)); },
    toString: function () { return curHref; },
    valueOf: function () { return loc; }
  });
  expose("Location", Location);
  Object.defineProperty(global, "location", { get: function () { return loc; }, set: function (v) { gotoURL(v); }, configurable: true, enumerable: true });

  function History() {}
  var historyLength = 1, historyState = null;
  function historyUrl(url) {
    if (url === undefined || url === null) return;
    var u = tryURL(String(url), baseHref()), cur = tryURL(curHref);
    if (!u || !cur || u.origin !== cur.origin) throw new DOMException("A history state object with URL '" + url + "' cannot be created in a document with origin '" + (cur ? cur.origin : "null") + "'.", "SecurityError");
    curHref = u.href;
  }
  def(History.prototype, "length", function () { return historyLength; });
  def(History.prototype, "state", function () { return historyState; });
  def(History.prototype, "scrollRestoration", function () { return "auto"; }, noop);
  methods(History.prototype, {
    pushState: function (state, title, url) { historyUrl(url); historyState = state === undefined ? null : state; historyLength++; },
    replaceState: function (state, title, url) { historyUrl(url); historyState = state === undefined ? null : state; },
    back: noop, forward: noop, go: noop
  });
  expose("History", History);
  expose("history", new History());

  // ======================================================================== nodes
  function Node() {}
  inherit(Node, EventTarget);
  Node.ELEMENT_NODE = 1; Node.ATTRIBUTE_NODE = 2; Node.TEXT_NODE = 3; Node.CDATA_SECTION_NODE = 4; Node.PROCESSING_INSTRUCTION_NODE = 7;
  Node.COMMENT_NODE = 8; Node.DOCUMENT_NODE = 9; Node.DOCUMENT_TYPE_NODE = 10; Node.DOCUMENT_FRAGMENT_NODE = 11;
  Node.DOCUMENT_POSITION_DISCONNECTED = 1; Node.DOCUMENT_POSITION_PRECEDING = 2; Node.DOCUMENT_POSITION_FOLLOWING = 4;
  Node.DOCUMENT_POSITION_CONTAINS = 8; Node.DOCUMENT_POSITION_CONTAINED_BY = 16;
  Object.keys(Node).forEach(function (k) { Node.prototype[k] = Node[k]; });

  function CharacterData() {}
  inherit(CharacterData, Node);
  function Text(data) { return makeText(doc, data === undefined ? "" : String(data)); }
  inherit(Text, CharacterData);
  function Comment(data) { return makeComment(doc, data === undefined ? "" : String(data)); }
  inherit(Comment, CharacterData);
  function DocumentType() {}
  inherit(DocumentType, Node);
  function DocumentFragment() { return makeFragment(doc); }
  inherit(DocumentFragment, Node);
  function Element() {}
  inherit(Element, Node);
  function HTMLElement() {}
  inherit(HTMLElement, Element);
  function Document() {}
  inherit(Document, Node);
  function HTMLDocument() {}
  inherit(HTMLDocument, Document);

  function initNode(n, d, type, name) {
    n.nodeType = type;
    n.nodeName = name;
    n.parentNode = null;
    n.childNodes = [];
    n.ownerDocument = d;
    return n;
  }
  function makeText(d, data) { var n = initNode(Object.create(Text.prototype), d, 3, "#text"); n.data = data; return n; }
  function makeComment(d, data) { var n = initNode(Object.create(Comment.prototype), d, 8, "#comment"); n.data = data; return n; }
  function makeFragment(d) { return initNode(Object.create(DocumentFragment.prototype), d, 11, "#document-fragment"); }
  function makeDoctype(d, name) { var n = initNode(Object.create(DocumentType.prototype), d, 10, name); n.name = name; n.publicId = ""; n.systemId = ""; return n; }

  function descendants(root) {
    var out = [], stack = [], kids = root.childNodes, i;
    for (i = kids.length - 1; i >= 0; i--) stack.push(kids[i]);
    while (stack.length) {
      var n = stack.pop();
      if (n.nodeType === 1) {
        out.push(n);
        var k = n.childNodes;
        for (i = k.length - 1; i >= 0; i--) stack.push(k[i]);
      }
    }
    return out;
  }
  function rootOf(n) { while (n.parentNode) n = n.parentNode; return n; }
  function isConnected(n) { return rootOf(n).nodeType === 9; }
  function textContentOf(n) {
    if (n.nodeType === 3 || n.nodeType === 8) return n.data;
    var out = [], stack = [], i;
    for (i = n.childNodes.length - 1; i >= 0; i--) stack.push(n.childNodes[i]);
    while (stack.length) {
      var c = stack.pop();
      if (c.nodeType === 3) out.push(c.data);
      else if (c.nodeType === 1) for (i = c.childNodes.length - 1; i >= 0; i--) stack.push(c.childNodes[i]);
    }
    return out.join("");
  }

  function detach(n) {
    var p = n.parentNode;
    if (!p) return;
    var i = p.childNodes.indexOf(n);
    if (i >= 0) p.childNodes.splice(i, 1);
    n.parentNode = null;
  }
  function insertNodes(parent, node, ref, method) {
    if (!node || typeof node.nodeType !== "number") {
      throw new TypeError("Failed to execute '" + method + "' on 'Node': parameter 1 is not of type 'Node'.");
    }
    if (parent.nodeType !== 1 && parent.nodeType !== 9 && parent.nodeType !== 11) {
      throw new DOMException("This node type does not support this method.", "HierarchyRequestError");
    }
    if (ref !== null && ref !== undefined && ref.parentNode !== parent) {
      throw new DOMException("Failed to execute '" + method + "' on 'Node': The node before which the new node is to be inserted is not a child of this node.", "NotFoundError");
    }
    for (var a = parent; a; a = a.parentNode) {
      if (a === node) throw new DOMException("Failed to execute '" + method + "' on 'Node': The new child element contains the parent.", "HierarchyRequestError");
    }
    if (node.nodeType === 9 || node.nodeType === 10 && parent.nodeType !== 9) {
      throw new DOMException("Failed to execute '" + method + "' on 'Node': The new child is not of an insertable type.", "HierarchyRequestError");
    }
    if (ref === node) ref = node.nextSibling;
    var list;
    if (node.nodeType === 11) {
      list = node.childNodes.splice(0, node.childNodes.length);
      list.forEach(function (c) { c.parentNode = null; });
    } else {
      detach(node);
      list = [node];
    }
    var idx = ref ? parent.childNodes.indexOf(ref) : parent.childNodes.length;
    Array.prototype.splice.apply(parent.childNodes, [idx, 0].concat(list));
    list.forEach(function (c) { c.parentNode = parent; });
    inserted(parent, list);
    return node;
  }
  function inserted(parent, list) {
    var connected = isConnected(parent);
    var forms = [];
    var owner = null;
    for (var p = parent; p; p = p.parentNode) if (p.nodeType === 1 && p.localName === "form") { owner = p; break; }
    if (owner) forms.push(owner);
    list.forEach(function (n) {
      if (n.nodeType !== 1) return;
      if (n.localName === "form") forms.push(n);
      else descendants(n).forEach(function (d) { if (d.localName === "form") forms.push(d); });
    });
    forms.forEach(refreshNames);
    if (!connected) return;
    list.forEach(function (n) {
      if (n.nodeType !== 1) return;
      if (n.localName === "script") runScriptElement(n);
      else descendants(n).forEach(function (d) { if (d.localName === "script") runScriptElement(d); });
    });
  }

  methods(Node.prototype, {
    appendChild: function (n) { return insertNodes(this, n, null, "appendChild"); },
    insertBefore: function (n, ref) { return insertNodes(this, n, ref === undefined ? null : ref, "insertBefore"); },
    removeChild: function (c) {
      if (!c || c.parentNode !== this) throw new DOMException("Failed to execute 'removeChild' on 'Node': The node to be removed is not a child of this node.", "NotFoundError");
      detach(c);
      var f = ownerFormOf(this);
      if (f) refreshNames(f);
      return c;
    },
    replaceChild: function (n, old) {
      if (!old || old.parentNode !== this) throw new DOMException("Failed to execute 'replaceChild' on 'Node': The node to be replaced is not a child of this node.", "NotFoundError");
      var next = old.nextSibling;
      if (n === next) next = n.nextSibling;
      detach(old);
      insertNodes(this, n, next, "replaceChild");
      return old;
    },
    hasChildNodes: function () { return this.childNodes.length > 0; },
    contains: function (n) { for (; n; n = n.parentNode) if (n === this) return true; return false; },
    getRootNode: function () { return rootOf(this); },
    normalize: noop,
    isSameNode: function (n) { return this === n; },
    isEqualNode: function (n) { return !!n && serialize(this) === serialize(n); },
    compareDocumentPosition: function (o) {
      if (o === this) return 0;
      if (rootOf(o) !== rootOf(this)) return 1 | 32 | 2;
      if (this.contains(o)) return 16 | 4;
      if (o.contains(this)) return 8 | 2;
      var all = [rootOf(this)].concat(descendants(rootOf(this)));
      return all.indexOf(o) < all.indexOf(this) ? 2 : 4;
    },
    cloneNode: function (deep) { return cloneNode(this, !!deep, this.ownerDocument || (this.nodeType === 9 ? this : doc)); },
    lookupNamespaceURI: function () { return null; },
    isDefaultNamespace: function () { return true; }
  });
  function ownerFormOf(n) {
    for (; n; n = n.parentNode) if (n.nodeType === 1 && n.localName === "form") return n;
    return null;
  }
  def(Node.prototype, "isConnected", function () { return isConnected(this); });
  def(Node.prototype, "parentElement", function () { var p = this.parentNode; return p && p.nodeType === 1 ? p : null; });
  def(Node.prototype, "firstChild", function () { return this.childNodes[0] || null; });
  def(Node.prototype, "lastChild", function () { return this.childNodes[this.childNodes.length - 1] || null; });
  def(Node.prototype, "nextSibling", function () {
    var p = this.parentNode; if (!p) return null;
    return p.childNodes[p.childNodes.indexOf(this) + 1] || null;
  });
  def(Node.prototype, "previousSibling", function () {
    var p = this.parentNode; if (!p) return null;
    var i = p.childNodes.indexOf(this);
    return i > 0 ? p.childNodes[i - 1] : null;
  });
  def(Node.prototype, "nextElementSibling", function () {
    var p = this.parentNode; if (!p) return null;
    for (var i = p.childNodes.indexOf(this) + 1; i < p.childNodes.length; i++) if (p.childNodes[i].nodeType === 1) return p.childNodes[i];
    return null;
  });
  def(Node.prototype, "previousElementSibling", function () {
    var p = this.parentNode; if (!p) return null;
    for (var i = p.childNodes.indexOf(this) - 1; i >= 0; i--) if (p.childNodes[i].nodeType === 1) return p.childNodes[i];
    return null;
  });
  def(Node.prototype, "nodeValue", function () { return this.nodeType === 3 || this.nodeType === 8 ? this.data : null; },
    function (v) { if (this.nodeType === 3 || this.nodeType === 8) this.data = textOf(v); });
  def(Node.prototype, "textContent", function () { return this.nodeType === 9 || this.nodeType === 10 ? null : textContentOf(this); },
    function (v) {
      if (this.nodeType === 3 || this.nodeType === 8) { this.data = textOf(v); return; }
      if (this.nodeType === 9) return;
      this.childNodes.splice(0).forEach(function (c) { c.parentNode = null; });
      v = textOf(v);
      if (v !== "") insertNodes(this, makeText(this.ownerDocument, v), null, "textContent");
    });
  def(CharacterData.prototype, "length", function () { return this.data.length; });
  def(CharacterData.prototype, "wholeText", function () { return this.data; });
  methods(CharacterData.prototype, {
    appendData: function (s) { this.data += s; },
    substringData: function (o, n) { return this.data.substr(o, n); },
    splitText: function (o) {
      var rest = makeText(this.ownerDocument, this.data.slice(o));
      this.data = this.data.slice(0, o);
      if (this.parentNode) this.parentNode.insertBefore(rest, this.nextSibling);
      return rest;
    }
  });

  // ---- child/parent node mixins
  function nodesFrom(args, d) {
    return slice.call(args).map(function (a) { return a && typeof a.nodeType === "number" ? a : makeText(d, String(a)); });
  }
  function fragmentOf(args, d) {
    var f = makeFragment(d);
    nodesFrom(args, d).forEach(function (n) { insertNodes(f, n, null, "append"); });
    return f;
  }
  methods(Node.prototype, {
    remove: function () { if (this.parentNode) detach(this); },
    before: function () {
      var p = this.parentNode; if (!p) return;
      var f = fragmentOf(arguments, this.ownerDocument);
      insertNodes(p, f, this, "before");
    },
    after: function () {
      var p = this.parentNode; if (!p) return;
      var f = fragmentOf(arguments, this.ownerDocument), next = this.nextSibling;
      insertNodes(p, f, next, "after");
    },
    replaceWith: function () {
      var p = this.parentNode; if (!p) return;
      var f = fragmentOf(arguments, this.ownerDocument), next = this.nextSibling;
      detach(this);
      insertNodes(p, f, next, "replaceWith");
    },
    append: function () { insertNodes(this, fragmentOf(arguments, this.ownerDocument || this), null, "append"); },
    prepend: function () { insertNodes(this, fragmentOf(arguments, this.ownerDocument || this), this.firstChild, "prepend"); },
    replaceChildren: function () {
      var f = fragmentOf(arguments, this.ownerDocument || this);
      this.childNodes.splice(0).forEach(function (c) { c.parentNode = null; });
      insertNodes(this, f, null, "replaceChildren");
    }
  });
  function elementChildren(n) { return n.childNodes.filter(function (c) { return c.nodeType === 1; }); }
  // An HTMLCollection: an array that also answers item(i), namedItem(name) and .name.
  function collection(arr) {
    hide(arr, "item", function (i) { return arr[i] || null; });
    hide(arr, "namedItem", function (name) {
      for (var i = 0; i < arr.length; i++) if (arr[i]._attrs && (arr[i]._attrs.id === name || arr[i]._attrs.name === name)) return arr[i];
      return null;
    });
    arr.forEach(function (e) {
      [e._attrs.id, e._attrs.name].forEach(function (k) { if (k && !(k in arr)) hide(arr, k, e); });
    });
    return arr;
  }
  [Element, Document, DocumentFragment].forEach(function (C) {
    def(C.prototype, "children", function () { return collection(elementChildren(this)); });
    def(C.prototype, "firstElementChild", function () { return elementChildren(this)[0] || null; });
    def(C.prototype, "lastElementChild", function () { var c = elementChildren(this); return c[c.length - 1] || null; });
    def(C.prototype, "childElementCount", function () { return elementChildren(this).length; });
    methods(C.prototype, {
      querySelector: function (s) { return queryAll(this, s, true)[0] || null; },
      querySelectorAll: function (s) { return queryAll(this, s, false); },
      getElementById: function (id) {
        id = String(id);
        var all = descendants(this);
        for (var i = 0; i < all.length; i++) if (all[i]._attrs.id === id) return all[i];
        return null;
      }
    });
  });
  [Element, Document].forEach(function (C) {
    methods(C.prototype, {
      getElementsByTagName: function (name) {
        name = String(name).toLowerCase();
        return collection(descendants(this).filter(function (e) { return name === "*" || e.localName === name; }));
      },
      getElementsByClassName: function (names) {
        var want = String(names).split(/\s+/).filter(Boolean);
        return collection(descendants(this).filter(function (e) {
          var have = (e._attrs["class"] || "").split(/\s+/);
          return want.length > 0 && want.every(function (w) { return have.indexOf(w) >= 0; });
        }));
      },
      getElementsByTagNameNS: function (ns, name) { return this.getElementsByTagName(name); }
    });
  });

  // ======================================================================== selectors
  var selectorCache = {};
  function parseNth(arg, fail) {
    var s = String(arg).trim().toLowerCase().replace(/\s+/g, "");
    if (s === "odd") return { a: 2, b: 1 };
    if (s === "even") return { a: 2, b: 0 };
    var m = /^([+-]?\d*)n([+-]\d+)?$/.exec(s);
    if (m) return { a: m[1] === "" || m[1] === "+" ? 1 : m[1] === "-" ? -1 : parseInt(m[1], 10), b: m[2] ? parseInt(m[2], 10) : 0 };
    if (/^[+-]?\d+$/.test(s)) return { a: 0, b: parseInt(s, 10) };
    return fail();
  }
  function nthMatches(ab, idx) {
    if (ab.a === 0) return idx === ab.b;
    var k = (idx - ab.b) / ab.a;
    return k >= 0 && Math.floor(k) === k;
  }
  function siblingsOf(e, ofType) {
    var p = e.parentNode;
    var sibs = p ? p.childNodes.filter(function (c) { return c.nodeType === 1 && (!ofType || c.localName === e.localName); }) : [e];
    return sibs;
  }
  function isControl(e) { return /^(input|select|textarea|button|fieldset|option|optgroup)$/.test(e.localName); }
  function makePseudo(name, arg, fail) {
    var sl, ab;
    switch (name) {
      case "first-child": return function (e) { return siblingsOf(e, false)[0] === e; };
      case "last-child": return function (e) { var s = siblingsOf(e, false); return s[s.length - 1] === e; };
      case "only-child": return function (e) { return siblingsOf(e, false).length === 1; };
      case "first-of-type": return function (e) { return siblingsOf(e, true)[0] === e; };
      case "last-of-type": return function (e) { var s = siblingsOf(e, true); return s[s.length - 1] === e; };
      case "only-of-type": return function (e) { return siblingsOf(e, true).length === 1; };
      case "nth-child": case "nth-of-type": case "nth-last-child": case "nth-last-of-type":
        ab = parseNth(arg, fail);
        return function (e) {
          var s = siblingsOf(e, /of-type/.test(name)), i = s.indexOf(e) + 1;
          if (/last/.test(name)) i = s.length - i + 1;
          return nthMatches(ab, i);
        };
      case "not": sl = parseSelector(arg); return function (e) { return !matchesList(e, sl); };
      case "is": case "where": case "matches": case "-webkit-any": case "-moz-any": sl = parseSelector(arg); return function (e) { return matchesList(e, sl); };
      case "has":
        sl = parseSelector(String(arg).replace(/^\s*[>+~]\s*/, ""));
        return function (e) { return descendants(e).some(function (d) { return matchesList(d, sl); }); };
      case "empty": return function (e) { return e.childNodes.every(function (c) { return c.nodeType === 8 || (c.nodeType === 3 && c.data === ""); }); };
      case "root": return function (e) { return !!doc && e === doc.documentElement; };
      case "scope": return function () { return true; };
      case "checked": return function (e) { return (e.localName === "input" && e.checked) || (e.localName === "option" && e.selected); };
      case "disabled": return function (e) { return isControl(e) && e.disabled; };
      case "enabled": return function (e) { return isControl(e) && !e.disabled; };
      case "required": return function (e) { return e._attrs.required !== undefined; };
      case "optional": return function (e) { return isControl(e) && e._attrs.required === undefined; };
      case "read-only": return function (e) { return !(/^(input|textarea)$/.test(e.localName) && e._attrs.readonly === undefined); };
      case "read-write": return function (e) { return /^(input|textarea)$/.test(e.localName) && e._attrs.readonly === undefined; };
      case "link": case "any-link": return function (e) { return /^(a|area)$/.test(e.localName) && e._attrs.href !== undefined; };
      case "hover": case "active": case "focus": case "visited": case "focus-within": case "focus-visible": case "target": case "selection":
        return function () { return false; };
      default: return fail();
    }
  }
  function parseSelector(sel) {
    sel = String(sel);
    if (hasOwn.call(selectorCache, sel)) return selectorCache[sel];
    var s = sel.trim(), i = 0, n = s.length;
    function fail() { throw new DOMException("'" + sel + "' is not a valid selector.", "SyntaxError"); }
    function skipWs() { while (i < n && /\s/.test(s.charAt(i))) i++; }
    function ident() {
      var st = i;
      while (i < n) {
        var ch = s.charAt(i);
        if (ch === "\\" && i + 1 < n) i += 2;
        else if (/[\w\-\u0080-￿]/.test(ch)) i++;
        else break;
      }
      if (st === i) fail();
      return s.slice(st, i).replace(/\\(.)/g, "$1");
    }
    function compound() {
      var cp = { tag: null, id: null, cls: [], attrs: [], pseudos: [], comb: null }, any = false;
      if (s.charAt(i) === "*") { i++; any = true; }
      else if (/[\w\-\\\u0080-￿]/.test(s.charAt(i))) { cp.tag = ident().toLowerCase(); any = true; }
      for (;;) {
        var ch = s.charAt(i);
        if (ch === "#") { i++; cp.id = ident(); any = true; }
        else if (ch === ".") { i++; cp.cls.push(ident()); any = true; }
        else if (ch === "[") {
          i++; skipWs();
          var name = ident().toLowerCase(), op = null, val = "", ci = false;
          skipWs();
          if (s.charAt(i) !== "]") {
            var o = s.charAt(i);
            if (o === "=") { op = "="; i++; }
            else if ("~|^$*".indexOf(o) >= 0 && s.charAt(i + 1) === "=") { op = o + "="; i += 2; }
            else fail();
            skipWs();
            var q = s.charAt(i);
            if (q === '"' || q === "'") {
              var e = s.indexOf(q, i + 1);
              if (e < 0) fail();
              val = s.slice(i + 1, e).replace(/\\(.)/g, "$1");
              i = e + 1;
            } else val = ident();
            skipWs();
            if (/[iI]/.test(s.charAt(i)) && /[\s\]]/.test(s.charAt(i + 1))) { ci = true; i++; skipWs(); }
          }
          if (s.charAt(i) !== "]") fail();
          i++;
          cp.attrs.push({ name: name, op: op, val: val, ci: ci });
          any = true;
        } else if (ch === ":") {
          i++;
          if (s.charAt(i) === ":") fail();
          var pn = ident().toLowerCase(), arg = null;
          if (s.charAt(i) === "(") {
            var depth = 1, st = ++i;
            while (i < n && depth) { var c2 = s.charAt(i); if (c2 === "(") depth++; else if (c2 === ")") depth--; i++; }
            if (depth) fail();
            arg = s.slice(st, i - 1);
          }
          cp.pseudos.push(makePseudo(pn, arg, fail));
          any = true;
        } else break;
      }
      if (!any) fail();
      return cp;
    }
    var list = [];
    if (!n) fail();
    for (;;) {
      skipWs();
      var parts = [], comb = null;
      for (;;) {
        var cp = compound();
        cp.comb = comb;
        parts.push(cp);
        var before = i;
        skipWs();
        var ch = s.charAt(i);
        if (i >= n || ch === ",") break;
        if (ch === ">" || ch === "+" || ch === "~") { comb = ch; i++; skipWs(); }
        else if (i > before) comb = " ";
        else fail();
      }
      list.push(parts);
      if (i >= n) break;
      i++;
    }
    selectorCache[sel] = list;
    return list;
  }
  function matchCompound(e, cp) {
    if (cp.tag !== null && e.localName !== cp.tag) return false;
    if (cp.id !== null && e._attrs.id !== cp.id) return false;
    var i;
    if (cp.cls.length) {
      var have = (e._attrs["class"] || "").split(/\s+/);
      for (i = 0; i < cp.cls.length; i++) if (have.indexOf(cp.cls[i]) < 0) return false;
    }
    for (i = 0; i < cp.attrs.length; i++) {
      var a = cp.attrs[i], v = e._attrs[a.name];
      if (v === undefined) return false;
      if (a.op === null) continue;
      var want = a.val;
      if (a.ci) { v = v.toLowerCase(); want = want.toLowerCase(); }
      switch (a.op) {
        case "=": if (v !== want) return false; break;
        case "~=": if (v.split(/\s+/).indexOf(want) < 0) return false; break;
        case "|=": if (v !== want && v.slice(0, want.length + 1) !== want + "-") return false; break;
        case "^=": if (!want || v.slice(0, want.length) !== want) return false; break;
        case "$=": if (!want || v.slice(-want.length) !== want) return false; break;
        case "*=": if (!want || v.indexOf(want) < 0) return false; break;
      }
    }
    for (i = 0; i < cp.pseudos.length; i++) if (!cp.pseudos[i](e)) return false;
    return true;
  }
  function matchComplex(e, parts, idx) {
    if (!matchCompound(e, parts[idx])) return false;
    if (idx === 0) return true;
    var p, sib;
    switch (parts[idx].comb) {
      case " ":
        for (p = e.parentNode; p && p.nodeType === 1; p = p.parentNode) if (matchComplex(p, parts, idx - 1)) return true;
        return false;
      case ">": p = e.parentNode; return !!p && p.nodeType === 1 && matchComplex(p, parts, idx - 1);
      case "+": sib = e.previousElementSibling; return !!sib && matchComplex(sib, parts, idx - 1);
      default:
        for (sib = e.previousElementSibling; sib; sib = sib.previousElementSibling) if (matchComplex(sib, parts, idx - 1)) return true;
        return false;
    }
  }
  function matchesList(e, list) {
    for (var i = 0; i < list.length; i++) if (matchComplex(e, list[i], list[i].length - 1)) return true;
    return false;
  }
  function queryAll(root, sel, first) {
    var list = parseSelector(sel), out = [], all = descendants(root);
    for (var i = 0; i < all.length; i++) {
      if (matchesList(all[i], list)) { out.push(all[i]); if (first) break; }
    }
    return out;
  }

  // ======================================================================== serialization and parsing
  var VOID = { area: 1, base: 1, br: 1, col: 1, embed: 1, hr: 1, img: 1, input: 1, link: 1, meta: 1, param: 1, source: 1, track: 1, wbr: 1, basefont: 1, bgsound: 1, frame: 1, keygen: 1 };
  var RAW = { style: 1, script: 1, xmp: 1, iframe: 1, noembed: 1, noframes: 1, plaintext: 1, noscript: 1 };
  function escText(s) { return s.replace(/&/g, "&amp;").replace(/ /g, "&nbsp;").replace(/</g, "&lt;").replace(/>/g, "&gt;"); }
  function escAttr(s) { return s.replace(/&/g, "&amp;").replace(/ /g, "&nbsp;").replace(/"/g, "&quot;"); }
  function ser(n, out) {
    var i;
    switch (n.nodeType) {
      case 1:
        out.push("<" + n.localName);
        Object.keys(n._attrs).forEach(function (k) { out.push(" " + k + '="' + escAttr(n._attrs[k]) + '"'); });
        out.push(">");
        if (VOID[n.localName] === 1) return;
        for (i = 0; i < n.childNodes.length; i++) ser(n.childNodes[i], out);
        out.push("</" + n.localName + ">");
        return;
      case 3: out.push(n.parentNode && n.parentNode.nodeType === 1 && RAW[n.parentNode.localName] === 1 ? n.data : escText(n.data)); return;
      case 8: out.push("<!--" + n.data + "-->"); return;
      case 10: out.push("<!DOCTYPE " + n.name + ">"); return;
      default: for (i = 0; i < n.childNodes.length; i++) ser(n.childNodes[i], out);
    }
  }
  function serialize(n) { var out = []; ser(n, out); return out.join(""); }
  function serializeChildren(n) {
    var out = [];
    for (var i = 0; i < n.childNodes.length; i++) ser(n.childNodes[i], out);
    return out.join("");
  }
  function fragmentFromHTML(d, html, ctx) {
    var f = makeFragment(d), list = JSON.parse(go.parseFragment(String(html), ctx || "body"));
    for (var i = 0; i < list.length; i++) {
      var c = buildNode(d, list[i], true);
      c.parentNode = f;
      f.childNodes.push(c);
    }
    return f;
  }

  // ======================================================================== elements
  var classes = {};
  function elementClass(name, proto, tags) {
    var C = function () {};
    inherit(C, proto || HTMLElement);
    classes[name] = C;
    expose(name, C);
    (tags || []).forEach(function (t) { tagClass[t] = C; });
    return C;
  }
  var tagClass = {};
  expose("Node", Node); expose("CharacterData", CharacterData); expose("Text", Text); expose("Comment", Comment);
  expose("DocumentType", DocumentType); expose("DocumentFragment", DocumentFragment); expose("Element", Element);
  expose("HTMLElement", HTMLElement); expose("Document", Document); expose("HTMLDocument", HTMLDocument);
  expose("SVGElement", function SVGElement() {});
  expose("ShadowRoot", function ShadowRoot() {});

  var HTMLFormElement = elementClass("HTMLFormElement", HTMLElement, ["form"]);
  var HTMLInputElement = elementClass("HTMLInputElement", HTMLElement, ["input"]);
  var HTMLSelectElement = elementClass("HTMLSelectElement", HTMLElement, ["select"]);
  var HTMLOptionElement = elementClass("HTMLOptionElement", HTMLElement, ["option"]);
  var HTMLTextAreaElement = elementClass("HTMLTextAreaElement", HTMLElement, ["textarea"]);
  var HTMLButtonElement = elementClass("HTMLButtonElement", HTMLElement, ["button"]);
  var HTMLAnchorElement = elementClass("HTMLAnchorElement", HTMLElement, ["a"]);
  var HTMLScriptElement = elementClass("HTMLScriptElement", HTMLElement, ["script"]);
  var HTMLIFrameElement = elementClass("HTMLIFrameElement", HTMLElement, ["iframe", "frame"]);
  var HTMLImageElement = elementClass("HTMLImageElement", HTMLElement, ["img"]);
  var HTMLCanvasElement = elementClass("HTMLCanvasElement", HTMLElement, ["canvas"]);
  elementClass("HTMLBodyElement", HTMLElement, ["body"]);
  elementClass("HTMLHeadElement", HTMLElement, ["head"]);
  elementClass("HTMLHtmlElement", HTMLElement, ["html"]);
  elementClass("HTMLDivElement", HTMLElement, ["div"]);
  elementClass("HTMLSpanElement", HTMLElement, ["span"]);
  elementClass("HTMLParagraphElement", HTMLElement, ["p"]);
  elementClass("HTMLMetaElement", HTMLElement, ["meta"]);
  elementClass("HTMLLinkElement", HTMLElement, ["link"]);
  elementClass("HTMLStyleElement", HTMLElement, ["style"]);
  elementClass("HTMLTitleElement", HTMLElement, ["title"]);
  elementClass("HTMLLabelElement", HTMLElement, ["label"]);
  elementClass("HTMLTableElement", HTMLElement, ["table"]);
  elementClass("HTMLHeadingElement", HTMLElement, ["h1", "h2", "h3", "h4", "h5", "h6"]);
  elementClass("HTMLUListElement", HTMLElement, ["ul"]);
  elementClass("HTMLLIElement", HTMLElement, ["li"]);
  elementClass("HTMLBRElement", HTMLElement, ["br"]);
  elementClass("HTMLTemplateElement", HTMLElement, ["template"]);
  elementClass("HTMLUnknownElement", HTMLElement, []);

  function makeElement(d, tag) {
    var C = tagClass[tag] || HTMLElement;
    var e = initNode(Object.create(C.prototype), d, 1, tag.toUpperCase());
    e.localName = tag;
    e.tagName = e.nodeName;
    e.namespaceURI = "http://www.w3.org/1999/xhtml";
    e._attrs = Object.create(null);
    return e;
  }
  function buildNode(d, j, started) {
    var i, n;
    switch (j.n) {
      case 1:
        n = makeElement(d, j.t);
        if (j.a) for (i = 0; i < j.a.length; i++) n._attrs[j.a[i][0]] = j.a[i][1];
        if (started) n._started = true;
        if (j.c) for (i = 0; i < j.c.length; i++) { var c = buildNode(d, j.c[i], started); c.parentNode = n; n.childNodes.push(c); }
        return n;
      case 3: return makeText(d, j.v || "");
      case 8: return makeComment(d, j.v || "");
      default: return makeDoctype(d, j.v || "html");
    }
  }
  function cloneNode(n, deep, d) {
    var c, i;
    switch (n.nodeType) {
      case 1:
        c = makeElement(d, n.localName);
        Object.keys(n._attrs).forEach(function (k) { c._attrs[k] = n._attrs[k]; });
        if (n._value !== undefined) c._value = n._value;
        if (n._checked !== undefined) c._checked = n._checked;
        if (n._selected !== undefined) c._selected = n._selected;
        if (n._started) c._started = true;
        break;
      case 3: return makeText(d, n.data);
      case 8: return makeComment(d, n.data);
      case 10: return makeDoctype(d, n.name);
      case 11: c = makeFragment(d); break;
      default: c = initNode(Object.create(HTMLDocument.prototype), null, 9, "#document"); c._isMain = false; c._url = n._url; break;
    }
    if (deep) {
      for (i = 0; i < n.childNodes.length; i++) {
        var k = cloneNode(n.childNodes[i], true, d);
        k.parentNode = c;
        c.childNodes.push(k);
      }
    }
    return c;
  }

  // ---- generic element API
  function setAttr(el, name, value) {
    name = String(name).toLowerCase();
    el._attrs[name] = String(value);
    attrChanged(el, name);
  }
  function attrChanged(el, name) {
    if (name === "style") el._style = null;
    else if (name === "name" || name === "id" || name === "form") {
      var f = ownerFormOf(el);
      if (f) refreshNames(f);
    }
  }
  methods(Element.prototype, {
    getAttribute: function (n) { var v = this._attrs[String(n).toLowerCase()]; return v === undefined ? null : v; },
    getAttributeNode: function (n) { var v = this.getAttribute(n); return v === null ? null : { name: String(n).toLowerCase(), value: v, nodeValue: v }; },
    setAttribute: function (n, v) { setAttr(this, n, v); },
    setAttributeNS: function (ns, n, v) { setAttr(this, n, v); },
    removeAttribute: function (n) { n = String(n).toLowerCase(); if (this._attrs[n] !== undefined) { delete this._attrs[n]; attrChanged(this, n); } },
    hasAttribute: function (n) { return this._attrs[String(n).toLowerCase()] !== undefined; },
    hasAttributes: function () { return Object.keys(this._attrs).length > 0; },
    getAttributeNames: function () { return Object.keys(this._attrs); },
    toggleAttribute: function (n, force) {
      var has = this.hasAttribute(n);
      if (force === undefined) force = !has;
      if (force && !has) this.setAttribute(n, ""); else if (!force && has) this.removeAttribute(n);
      return !!force;
    },
    matches: function (s) { return matchesList(this, parseSelector(s)); },
    webkitMatchesSelector: function (s) { return matchesList(this, parseSelector(s)); },
    closest: function (s) {
      var list = parseSelector(s);
      for (var n = this; n && n.nodeType === 1; n = n.parentNode) if (matchesList(n, list)) return n;
      return null;
    },
    insertAdjacentHTML: function (pos, html) {
      var f = fragmentFromHTML(this.ownerDocument, html, this.localName);
      insertAdjacent(this, pos, f);
    },
    insertAdjacentElement: function (pos, el) { insertAdjacent(this, pos, el); return el; },
    insertAdjacentText: function (pos, text) { insertAdjacent(this, pos, makeText(this.ownerDocument, String(text))); },
    attachShadow: function () { var f = makeFragment(this.ownerDocument); f.host = this; this._shadow = f; return f; },
    getBoundingClientRect: function () { return { x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 }; },
    getClientRects: function () { return []; },
    scrollIntoView: noop, scrollTo: noop, scrollBy: noop, scroll: noop, focus: function () { focusElement(this); }, blur: function () { blurElement(this); },
    click: function () { if (this.disabled) return; dispatch(this, new MouseEvent("click", { bubbles: true, cancelable: true })); },
    animate: function () { return { cancel: noop, finish: noop, play: noop, pause: noop, onfinish: null, finished: Promise.resolve() }; },
    setPointerCapture: noop, releasePointerCapture: noop, requestFullscreen: function () { return Promise.resolve(); }
  });
  function insertAdjacent(el, pos, node) {
    switch (String(pos).toLowerCase()) {
      case "beforebegin": if (el.parentNode) insertNodes(el.parentNode, node, el, "insertAdjacent"); break;
      case "afterbegin": insertNodes(el, node, el.firstChild, "insertAdjacent"); break;
      case "beforeend": insertNodes(el, node, null, "insertAdjacent"); break;
      case "afterend": if (el.parentNode) insertNodes(el.parentNode, node, el.nextSibling, "insertAdjacent"); break;
      default: throw new DOMException("The value provided ('" + pos + "') is not one of 'beforeBegin', 'afterBegin', 'beforeEnd', or 'afterEnd'.", "SyntaxError");
    }
  }
  def(Element.prototype, "attributes", function () {
    var self = this, list = Object.keys(this._attrs).map(function (k) { return { name: k, nodeName: k, value: self._attrs[k], nodeValue: self._attrs[k], specified: true }; });
    hide(list, "getNamedItem", function (n) { return list.filter(function (a) { return a.name === String(n).toLowerCase(); })[0] || null; });
    hide(list, "item", function (i) { return list[i] || null; });
    return list;
  });
  def(Element.prototype, "innerHTML", function () { return serializeChildren(this); }, function (v) {
    var f = fragmentFromHTML(this.ownerDocument, textOf(v), this.localName);
    this.childNodes.splice(0).forEach(function (c) { c.parentNode = null; });
    insertNodes(this, f, null, "innerHTML");
  });
  def(Element.prototype, "outerHTML", function () { return serialize(this); }, function (v) {
    var p = this.parentNode;
    if (!p || p.nodeType !== 1) return;
    var f = fragmentFromHTML(this.ownerDocument, textOf(v), p.localName), next = this.nextSibling;
    detach(this);
    insertNodes(p, f, next, "outerHTML");
  });
  def(Element.prototype, "innerText", function () { return textContentOf(this); }, function (v) { this.textContent = v; });
  def(Element.prototype, "outerText", function () { return textContentOf(this); }, function (v) { this.textContent = v; });
  def(Element.prototype, "prefix", function () { return null; });
  def(Element.prototype, "shadowRoot", function () { return null; });
  def(Element.prototype, "id", function () { return this._attrs.id || ""; }, function (v) { this.setAttribute("id", v); });
  def(Element.prototype, "className", function () { return this._attrs["class"] || ""; }, function (v) { this.setAttribute("class", v); });
  def(Element.prototype, "slot", function () { return this._attrs.slot || ""; }, function (v) { this.setAttribute("slot", v); });
  ["clientWidth", "clientHeight", "clientTop", "clientLeft", "offsetWidth", "offsetHeight", "offsetTop", "offsetLeft", "scrollWidth", "scrollHeight"].forEach(function (k) {
    def(Element.prototype, k, function () { return 0; });
  });
  ["scrollTop", "scrollLeft"].forEach(function (k) { def(Element.prototype, k, function () { return 0; }, noop); });
  def(Element.prototype, "offsetParent", function () { return null; });
  def(Element.prototype, "classList", function () {
    var el = this;
    function tokens() { return (el._attrs["class"] || "").split(/\s+/).filter(Boolean); }
    function put(t) { el.setAttribute("class", t.join(" ")); }
    var api = {
      add: function () { var t = tokens(); slice.call(arguments).forEach(function (c) { if (t.indexOf(c) < 0) t.push(String(c)); }); put(t); },
      remove: function () { var a = slice.call(arguments).map(String); put(tokens().filter(function (c) { return a.indexOf(c) < 0; })); },
      contains: function (c) { return tokens().indexOf(String(c)) >= 0; },
      toggle: function (c, force) {
        c = String(c);
        var has = tokens().indexOf(c) >= 0;
        if (force === undefined) force = !has;
        if (force && !has) api.add(c); else if (!force && has) api.remove(c);
        return !!force;
      },
      replace: function (a, b) { var t = tokens(), i = t.indexOf(String(a)); if (i < 0) return false; t[i] = String(b); put(t); return true; },
      item: function (i) { return tokens()[i] || null; },
      forEach: function (f) { tokens().forEach(f); },
      toString: function () { return el._attrs["class"] || ""; },
      supports: function () { return true; }
    };
    Object.defineProperty(api, "length", { get: function () { return tokens().length; } });
    Object.defineProperty(api, "value", { get: function () { return el._attrs["class"] || ""; }, set: function (v) { el.setAttribute("class", v); } });
    return api;
  });
  def(Element.prototype, "dataset", function () {
    var el = this;
    return new Proxy({}, {
      get: function (t, p) { return typeof p === "string" ? el._attrs["data-" + kebab(p)] : undefined; },
      set: function (t, p, v) { if (typeof p === "string") el.setAttribute("data-" + kebab(p), v); return true; },
      has: function (t, p) { return typeof p === "string" && el._attrs["data-" + kebab(p)] !== undefined; },
      deleteProperty: function (t, p) { if (typeof p === "string") el.removeAttribute("data-" + kebab(p)); return true; },
      ownKeys: function () {
        return Object.keys(el._attrs).filter(function (k) { return k.slice(0, 5) === "data-"; })
          .map(function (k) { return k.slice(5).replace(/-([a-z])/g, function (m, c) { return c.toUpperCase(); }); });
      },
      getOwnPropertyDescriptor: function (t, p) {
        var v = typeof p === "string" ? el._attrs["data-" + kebab(p)] : undefined;
        return v === undefined ? undefined : { value: v, enumerable: true, configurable: true, writable: true };
      }
    });
  });
  function makeStyle(el) {
    var props = {};
    function parse(text) {
      props = {};
      String(text).split(";").forEach(function (d) {
        var i = d.indexOf(":");
        if (i > 0) props[d.slice(0, i).trim().toLowerCase()] = d.slice(i + 1).trim();
      });
    }
    function text() { return Object.keys(props).map(function (k) { return k + ": " + props[k] + ";"; }).join(" "); }
    function sync() { var t = text(); if (t) el._attrs.style = t; else delete el._attrs.style; }
    if (el._attrs.style) parse(el._attrs.style);
    var api = {
      setProperty: function (k, v) { props[String(k).toLowerCase()] = String(v); sync(); },
      getPropertyValue: function (k) { return props[String(k).toLowerCase()] || ""; },
      getPropertyPriority: function () { return ""; },
      removeProperty: function (k) { k = String(k).toLowerCase(); var o = props[k] || ""; delete props[k]; sync(); return o; },
      item: function (i) { return Object.keys(props)[i] || ""; }
    };
    return new Proxy({}, {
      get: function (t, p) {
        if (typeof p !== "string") return undefined;
        if (p === "cssText") return text();
        if (p === "length") return Object.keys(props).length;
        if (hasOwn.call(api, p)) return api[p];
        return props[kebab(p)] || "";
      },
      set: function (t, p, v) {
        if (typeof p !== "string") return true;
        if (p === "cssText") { parse(v); sync(); return true; }
        props[kebab(p)] = String(v);
        sync();
        return true;
      },
      has: function () { return true; }
    });
  }
  def(HTMLElement.prototype, "style", function () { return this._style || (this._style = makeStyle(this)); },
    function (v) { this.style.cssText = v; });
  reflect(HTMLElement.prototype, "title");
  reflect(HTMLElement.prototype, "lang");
  reflect(HTMLElement.prototype, "dir");
  reflect(HTMLElement.prototype, "accessKey");
  reflectBool(HTMLElement.prototype, "hidden");
  reflectInt(HTMLElement.prototype, "tabIndex", -1, "tabindex");
  def(HTMLElement.prototype, "isContentEditable", function () { return this._attrs.contenteditable === "" || this._attrs.contenteditable === "true"; });
  def(HTMLElement.prototype, "contentEditable", function () { return this._attrs.contenteditable || "inherit"; }, function (v) { this.setAttribute("contenteditable", v); });
  def(HTMLElement.prototype, "draggable", function () { return this._attrs.draggable === "true"; }, function (v) { this.setAttribute("draggable", !!v); });
  def(HTMLElement.prototype, "spellcheck", function () { return true; }, noop);
  methods(HTMLElement.prototype, {});

  // ---- focus
  function focusElement(el) {
    if (!doc || doc._active === el) return;
    var prev = doc._active;
    if (prev) blurElement(prev);
    doc._active = el;
    dispatch(el, new global.FocusEvent("focus", { bubbles: false }));
    dispatch(el, new global.FocusEvent("focusin", { bubbles: true }));
  }
  function blurElement(el) {
    if (!doc || doc._active !== el) return;
    doc._active = null;
    dispatch(el, new global.FocusEvent("blur", { bubbles: false }));
    dispatch(el, new global.FocusEvent("focusout", { bubbles: true }));
  }

  // ---- anchors
  function urlReflect(proto, prop, attr) {
    def(proto, prop, function () {
      var v = this._attrs[attr];
      if (v === undefined) return "";
      var u = tryURL(v.trim(), baseHref());
      return u ? u.href : v;
    }, function (v) { this.setAttribute(attr, v); });
  }
  urlReflect(HTMLAnchorElement.prototype, "href", "href");
  ["protocol", "host", "hostname", "port", "pathname", "search", "hash", "origin"].forEach(function (k) {
    def(HTMLAnchorElement.prototype, k, function () { var u = tryURL(this.href); return u ? u[k] : ""; }, function (v) {
      var u = tryURL(this.href); if (!u || k === "origin") return;
      u[k] = v; this.setAttribute("href", u.href);
    });
  });
  reflect(HTMLAnchorElement.prototype, "target");
  reflect(HTMLAnchorElement.prototype, "rel");
  reflect(HTMLAnchorElement.prototype, "download");
  reflect(HTMLAnchorElement.prototype, "type");
  def(HTMLAnchorElement.prototype, "text", function () { return textContentOf(this); }, function (v) { this.textContent = v; });
  methods(HTMLAnchorElement.prototype, { toString: function () { return this.href; } });

  // ---- scripts
  var SCRIPT_TYPE = /^(|module|(text|application)\/(x-)?(java|ecma)script(;.*)?)$/i;
  function runScriptElement(el) {
    if (el._started) return;
    var type = (el._attrs.type || "").trim();
    if (!SCRIPT_TYPE.test(type) && !/javascript|ecmascript/i.test(type)) return;
    el._started = true;
    if (el._attrs.src !== undefined) return;
    var code = textContentOf(el);
    if (!code) return;
    var prev = doc._current;
    doc._current = el;
    try { go.runScript(code); } finally { doc._current = prev; }
  }
  reflect(HTMLScriptElement.prototype, "src");
  reflect(HTMLScriptElement.prototype, "type");
  reflect(HTMLScriptElement.prototype, "charset");
  reflect(HTMLScriptElement.prototype, "crossOrigin", "crossorigin");
  reflect(HTMLScriptElement.prototype, "integrity");
  reflect(HTMLScriptElement.prototype, "nonce");
  reflectBool(HTMLScriptElement.prototype, "async");
  reflectBool(HTMLScriptElement.prototype, "defer");
  def(HTMLScriptElement.prototype, "text", function () { return textContentOf(this); }, function (v) { this.textContent = v; });

  // ---- iframes, images, canvas
  reflect(HTMLIFrameElement.prototype, "src");
  reflect(HTMLIFrameElement.prototype, "name");
  reflect(HTMLIFrameElement.prototype, "width");
  reflect(HTMLIFrameElement.prototype, "height");
  def(HTMLIFrameElement.prototype, "contentWindow", function () { return isConnected(this) ? global : null; });
  def(HTMLIFrameElement.prototype, "contentDocument", function () { return isConnected(this) ? doc : null; });
  reflect(HTMLImageElement.prototype, "src");
  reflect(HTMLImageElement.prototype, "alt");
  reflect(HTMLImageElement.prototype, "width");
  reflect(HTMLImageElement.prototype, "height");
  def(HTMLImageElement.prototype, "complete", function () { return true; });
  def(HTMLImageElement.prototype, "naturalWidth", function () { return 0; });
  def(HTMLImageElement.prototype, "naturalHeight", function () { return 0; });
  expose("Image", function Image(w, h) {
    var i = makeElement(doc, "img");
    if (w !== undefined) i.setAttribute("width", w);
    if (h !== undefined) i.setAttribute("height", h);
    return i;
  });
  reflectInt(HTMLCanvasElement.prototype, "width", 300);
  reflectInt(HTMLCanvasElement.prototype, "height", 150);
  methods(HTMLCanvasElement.prototype, { getContext: function () { return null; }, toDataURL: function () { return "data:,"; }, toBlob: function (cb) { global.setTimeout(function () { cb(null); }, 0); } });

  // ======================================================================== forms
  function ownerForm(el) {
    var f = el._attrs.form;
    if (f !== undefined) {
      var t = doc && doc.getElementById(f);
      return t && t.localName === "form" ? t : null;
    }
    return ownerFormOf(el.parentNode);
  }
  function isListed(e) {
    var t = e.localName;
    return t === "button" || t === "fieldset" || t === "select" || t === "textarea" || t === "object" || t === "output" || (t === "input" && e.type !== "image");
  }
  function formElements(form) {
    var root = rootOf(form);
    return descendants(root).filter(function (e) { return isListed(e) && ownerForm(e) === form; });
  }
  function refreshNames(form) {
    if (form._named) form._named.forEach(function (k) { delete form[k]; });
    var names = [], seen = {};
    formElements(form).forEach(function (e) {
      [e._attrs.id, e._attrs.name].forEach(function (k) {
        if (!k || seen[k]) return;
        seen[k] = true;
        if (k in HTMLFormElement.prototype || hasOwn.call(form, k) && names.indexOf(k) < 0) return;
        names.push(k);
        Object.defineProperty(form, k, {
          get: function () {
            var all = formElements(form).filter(function (x) { return x._attrs.id === k || x._attrs.name === k; });
            return all.length === 1 ? all[0] : all.length ? collection(all) : undefined;
          },
          configurable: true, enumerable: false
        });
      });
    });
    form._named = names;
  }

  function inputType(el) {
    var t = (el._attrs.type || "text").toLowerCase();
    return /^(hidden|text|search|tel|url|email|password|date|month|week|time|datetime-local|number|range|color|checkbox|radio|file|submit|image|reset|button)$/.test(t) ? t : "text";
  }
  def(HTMLInputElement.prototype, "type", function () { return inputType(this); }, function (v) { this.setAttribute("type", v); });
  def(HTMLInputElement.prototype, "value", function () {
    if (this._value !== undefined) return this._value;
    var t = inputType(this), v = this._attrs.value;
    if (v === undefined) return t === "checkbox" || t === "radio" ? "on" : "";
    return t === "file" ? "" : v;
  }, function (v) { this._value = textOf(v); });
  def(HTMLInputElement.prototype, "defaultValue", function () { return this._attrs.value || ""; }, function (v) { this.setAttribute("value", v); });
  def(HTMLInputElement.prototype, "checked", function () { return this._checked !== undefined ? this._checked : this._attrs.checked !== undefined; },
    function (v) {
      v = !!v;
      if (v && inputType(this) === "radio" && this._attrs.name) {
        var self = this, f = ownerForm(this);
        descendants(rootOf(this)).forEach(function (e) {
          if (e !== self && e.localName === "input" && inputType(e) === "radio" && e._attrs.name === self._attrs.name && ownerForm(e) === f) e._checked = false;
        });
      }
      this._checked = v;
    });
  def(HTMLInputElement.prototype, "defaultChecked", function () { return this._attrs.checked !== undefined; }, function (v) { if (v) this.setAttribute("checked", ""); else this.removeAttribute("checked"); });
  def(HTMLInputElement.prototype, "form", function () { return ownerForm(this); });
  def(HTMLInputElement.prototype, "files", function () { var f = []; f.item = function () { return null; }; return f; });
  def(HTMLInputElement.prototype, "valueAsNumber", function () { return parseFloat(this.value); });
  def(HTMLInputElement.prototype, "selectionStart", function () { return this.value.length; }, noop);
  def(HTMLInputElement.prototype, "selectionEnd", function () { return this.value.length; }, noop);
  ["name", "placeholder", "pattern", "min", "max", "step", "accept", "autocomplete", "alt", "src", "size", "maxLength", "minLength", "formAction", "formMethod", "formEnctype", "formTarget"].forEach(function (k) {
    reflect(HTMLInputElement.prototype, k, k.toLowerCase());
  });
  ["disabled", "readOnly", "required", "multiple", "autofocus", "indeterminate", "formNoValidate"].forEach(function (k) {
    reflectBool(HTMLInputElement.prototype, k, k.toLowerCase());
  });
  methods(HTMLInputElement.prototype, {
    select: noop, setSelectionRange: noop, setCustomValidity: noop, checkValidity: function () { return true; }, reportValidity: function () { return true; },
    stepUp: noop, stepDown: noop, showPicker: noop
  });
  def(HTMLInputElement.prototype, "validity", function () { return { valid: true, valueMissing: false, customError: false }; });
  def(HTMLInputElement.prototype, "validationMessage", function () { return ""; });
  def(HTMLInputElement.prototype, "willValidate", function () { return true; });
  def(HTMLInputElement.prototype, "labels", function () { return []; });

  def(HTMLTextAreaElement.prototype, "value", function () { return this._value !== undefined ? this._value : textContentOf(this); }, function (v) { this._value = textOf(v); });
  def(HTMLTextAreaElement.prototype, "defaultValue", function () { return textContentOf(this); }, function (v) { this.textContent = v; });
  def(HTMLTextAreaElement.prototype, "type", function () { return "textarea"; });
  def(HTMLTextAreaElement.prototype, "form", function () { return ownerForm(this); });
  def(HTMLTextAreaElement.prototype, "textLength", function () { return this.value.length; });
  ["name", "placeholder", "rows", "cols", "wrap", "autocomplete"].forEach(function (k) { reflect(HTMLTextAreaElement.prototype, k, k.toLowerCase()); });
  ["disabled", "readOnly", "required", "autofocus"].forEach(function (k) { reflectBool(HTMLTextAreaElement.prototype, k, k.toLowerCase()); });
  methods(HTMLTextAreaElement.prototype, { select: noop, setSelectionRange: noop, setCustomValidity: noop, checkValidity: function () { return true; }, reportValidity: function () { return true; } });

  function optionsOf(sel) {
    return descendants(sel).filter(function (e) { return e.localName === "option"; });
  }
  function optionDefaultSelected(o) { return o._selected !== undefined ? o._selected : o._attrs.selected !== undefined; }
  def(HTMLOptionElement.prototype, "selected", function () {
    if (optionDefaultSelected(this)) return true;
    var s = selectOf(this);
    if (!s || s._attrs.multiple !== undefined || s._attrs.size !== undefined) return false;
    var opts = optionsOf(s);
    if (opts.some(optionDefaultSelected)) return false;
    return opts.filter(function (o) { return o._attrs.disabled === undefined; })[0] === this;
  },
    function (v) {
      v = !!v;
      if (v) {
        var s = selectOf(this);
        if (s && !s.multiple) optionsOf(s).forEach(function (o) { if (o !== this) o._selected = false; }, this);
      }
      this._selected = v;
    });
  def(HTMLOptionElement.prototype, "defaultSelected", function () { return this._attrs.selected !== undefined; }, function (v) { if (v) this.setAttribute("selected", ""); else this.removeAttribute("selected"); });
  def(HTMLOptionElement.prototype, "value", function () { return this._attrs.value !== undefined ? this._attrs.value : this.text; }, function (v) { this.setAttribute("value", v); });
  def(HTMLOptionElement.prototype, "text", function () { return textContentOf(this).replace(/\s+/g, " ").trim(); }, function (v) { this.textContent = v; });
  def(HTMLOptionElement.prototype, "label", function () { return this._attrs.label !== undefined ? this._attrs.label : this.text; }, function (v) { this.setAttribute("label", v); });
  def(HTMLOptionElement.prototype, "index", function () { var s = selectOf(this); return s ? optionsOf(s).indexOf(this) : 0; });
  def(HTMLOptionElement.prototype, "form", function () { var s = selectOf(this); return s ? ownerForm(s) : null; });
  reflectBool(HTMLOptionElement.prototype, "disabled");
  function selectOf(o) {
    for (var p = o.parentNode; p; p = p.parentNode) if (p.nodeType === 1 && p.localName === "select") return p;
    return null;
  }
  expose("Option", function Option(text, value, defaultSelected, selected) {
    var o = makeElement(doc, "option");
    if (text !== undefined) o.textContent = text;
    if (value !== undefined) o.setAttribute("value", value);
    if (defaultSelected) o.setAttribute("selected", "");
    if (selected) o._selected = true;
    return o;
  });
  function selectedOptions(sel) {
    var opts = optionsOf(sel), chosen = opts.filter(function (o) { return o.selected; });
    if (!sel.multiple) {
      if (chosen.length > 1) chosen = [chosen[chosen.length - 1]];
      if (!chosen.length) {
        var first = opts.filter(function (o) { return !o.disabled; })[0];
        if (first && sel._attrs.size === undefined) chosen = [first];
      }
    }
    return chosen;
  }
  def(HTMLSelectElement.prototype, "options", function () { return collection(optionsOf(this)); });
  def(HTMLSelectElement.prototype, "selectedOptions", function () { return collection(selectedOptions(this)); });
  def(HTMLSelectElement.prototype, "selectedIndex", function () { var c = selectedOptions(this); return c.length ? optionsOf(this).indexOf(c[0]) : -1; },
    function (i) { optionsOf(this).forEach(function (o, k) { o._selected = k === i; }); });
  def(HTMLSelectElement.prototype, "value", function () { var c = selectedOptions(this); return c.length ? c[0].value : ""; }, function (v) {
    var found = false;
    optionsOf(this).forEach(function (o) { var m = !found && o.value === String(v); o._selected = m; if (m) found = true; });
  });
  def(HTMLSelectElement.prototype, "length", function () { return optionsOf(this).length; });
  def(HTMLSelectElement.prototype, "type", function () { return this.multiple ? "select-multiple" : "select-one"; });
  def(HTMLSelectElement.prototype, "form", function () { return ownerForm(this); });
  reflect(HTMLSelectElement.prototype, "name");
  reflectBool(HTMLSelectElement.prototype, "disabled");
  reflectBool(HTMLSelectElement.prototype, "multiple");
  reflectBool(HTMLSelectElement.prototype, "required");
  methods(HTMLSelectElement.prototype, {
    add: function (o, before) { insertNodes(this, o, before === undefined ? null : before, "add"); },
    remove: function (i) { if (arguments.length === 0) { Node.prototype.remove.call(this); return; } var o = optionsOf(this)[i]; if (o) detach(o); },
    item: function (i) { return optionsOf(this)[i] || null; },
    setCustomValidity: noop, checkValidity: function () { return true; }, reportValidity: function () { return true; }
  });

  def(HTMLButtonElement.prototype, "type", function () {
    var t = (this._attrs.type || "submit").toLowerCase();
    return t === "button" || t === "reset" ? t : "submit";
  }, function (v) { this.setAttribute("type", v); });
  def(HTMLButtonElement.prototype, "value", function () { return this._attrs.value || ""; }, function (v) { this.setAttribute("value", v); });
  def(HTMLButtonElement.prototype, "form", function () { return ownerForm(this); });
  reflect(HTMLButtonElement.prototype, "name");
  ["formAction", "formMethod", "formEnctype", "formTarget"].forEach(function (k) { reflect(HTMLButtonElement.prototype, k, k.toLowerCase()); });
  reflectBool(HTMLButtonElement.prototype, "disabled");
  methods(HTMLButtonElement.prototype, { setCustomValidity: noop, checkValidity: function () { return true; }, reportValidity: function () { return true; } });

  def(HTMLFormElement.prototype, "elements", function () { return collection(formElements(this)); });
  def(HTMLFormElement.prototype, "length", function () { return formElements(this).length; });
  def(HTMLFormElement.prototype, "action", function () {
    var a = this._attrs.action;
    if (a === undefined || a === "") return stripHash(curHref);
    var u = tryURL(a.trim(), baseHref());
    return u ? u.href : a;
  }, function (v) { this.setAttribute("action", v); });
  def(HTMLFormElement.prototype, "method", function () {
    var m = (this._attrs.method || "").toLowerCase();
    return m === "post" || m === "dialog" ? m : "get";
  }, function (v) { this.setAttribute("method", v); });
  def(HTMLFormElement.prototype, "enctype", function () {
    var e = (this._attrs.enctype || "").toLowerCase();
    return e === "multipart/form-data" || e === "text/plain" ? e : "application/x-www-form-urlencoded";
  }, function (v) { this.setAttribute("enctype", v); });
  def(HTMLFormElement.prototype, "encoding", function () { return this.enctype; }, function (v) { this.setAttribute("enctype", v); });
  reflect(HTMLFormElement.prototype, "target");
  reflect(HTMLFormElement.prototype, "name");
  reflect(HTMLFormElement.prototype, "acceptCharset", "accept-charset");
  reflect(HTMLFormElement.prototype, "autocomplete");
  reflectBool(HTMLFormElement.prototype, "noValidate", "novalidate");

  function inDisabledFieldset(e) {
    for (var p = e.parentNode; p && p.nodeType === 1; p = p.parentNode) if (p.localName === "fieldset" && p._attrs.disabled !== undefined) return true;
    return false;
  }
  function formEntries(form, submitter) {
    var out = [];
    formElements(form).forEach(function (e) {
      var name = e._attrs.name;
      if (e._attrs.disabled !== undefined || inDisabledFieldset(e)) return;
      var tag = e.localName;
      if (tag === "button") {
        if (e === submitter && name) out.push([name, e.value]);
        return;
      }
      if (tag === "input") {
        var t = inputType(e);
        if (t === "submit" || t === "button" || t === "reset" || t === "image") {
          if (e === submitter && name) out.push([name, e.value]);
          return;
        }
        if (!name) return;
        if ((t === "checkbox" || t === "radio") && !e.checked) return;
        if (t === "file") { out.push([name, { file: "" }]); return; }
        out.push([name, e.value]);
        return;
      }
      if (!name) return;
      if (tag === "select") {
        selectedOptions(e).forEach(function (o) { if (!o.disabled) out.push([name, o.value]); });
        return;
      }
      if (tag === "textarea") out.push([name, e.value]);
    });
    if (submitter && submitter.localName === "input" && inputType(submitter) === "image" && submitter._attrs.name) {
      out.push([submitter._attrs.name + ".x", "0"], [submitter._attrs.name + ".y", "0"]);
    }
    return out;
  }
  function formEncode(s) {
    s = String(s).replace(/\r\n|\r|\n/g, "\r\n");
    var enc;
    try { enc = encodeURIComponent(s); } catch (e) { enc = encodeURIComponent(s.replace(/[\ud800-\udfff]/g, "�")); }
    return enc.replace(/%20/g, "+").replace(/[!'()~]/g, function (c) { return "%" + c.charCodeAt(0).toString(16).toUpperCase(); });
  }
  function urlencoded(entries) {
    return entries.map(function (e) { return formEncode(e[0]) + "=" + formEncode(typeof e[1] === "string" ? e[1] : e[1].file); }).join("&");
  }
  function multipart(entries) {
    var chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789", rnd = new Uint8Array(go.random(16)), b = "----WebKitFormBoundary";
    for (var i = 0; i < 16; i++) b += chars.charAt(rnd[i] % chars.length);
    function q(s) { return String(s).replace(/\r\n|\r|\n/g, "\r\n").replace(/\r/g, "%0D").replace(/\n/g, "%0A").replace(/"/g, "%22"); }
    var body = entries.map(function (e) {
      var head = '--' + b + '\r\nContent-Disposition: form-data; name="' + q(e[0]) + '"';
      if (typeof e[1] === "string") return head + "\r\n\r\n" + e[1].replace(/\r\n|\r|\n/g, "\r\n") + "\r\n";
      return head + '; filename="' + q(e[1].file) + '"\r\nContent-Type: application/octet-stream\r\n\r\n\r\n';
    }).join("") + "--" + b + "--\r\n";
    return { body: body, type: "multipart/form-data; boundary=" + b };
  }
  function submitForm(form, submitter) {
    function pick(prop, attr) { return submitter && submitter._attrs[attr] !== undefined ? submitter._attrs[attr] : form._attrs[prop]; }
    var m = String(pick("method", "formmethod") || "").toLowerCase();
    m = m === "post" ? "post" : m === "dialog" ? "dialog" : "get";
    if (m === "dialog") return;
    var a = pick("action", "formaction"), action;
    if (a === undefined || a === null || String(a) === "") action = stripHash(curHref);
    else {
      if (/^\s*javascript:/i.test(a)) return;
      var u = tryURL(String(a).trim(), baseHref());
      if (!u) return;
      action = u.href;
    }
    var entries = formEntries(form, submitter);
    if (m === "get") {
      navigate("GET", stripHash(action).replace(/\?.*$/, "") + "?" + urlencoded(entries));
      return;
    }
    var enc = String(pick("enctype", "formenctype") || "").toLowerCase();
    var hasFile = entries.some(function (e) { return typeof e[1] !== "string"; });
    if (enc === "multipart/form-data" && hasFile) {
      var mp = multipart(entries);
      navigate("POST", stripHash(action), mp.body, mp.type);
    } else {
      navigate("POST", stripHash(action), urlencoded(entries), "application/x-www-form-urlencoded");
    }
  }
  methods(HTMLFormElement.prototype, {
    submit: function () { submitForm(this, null); },
    requestSubmit: function (submitter) {
      if (submitter !== undefined && submitter !== null) {
        var ok = submitter && (submitter.localName === "button" ? submitter.type === "submit" : submitter.localName === "input" && /^(submit|image)$/.test(inputType(submitter)));
        if (!ok) throw new TypeError("Failed to execute 'requestSubmit' on 'HTMLFormElement': The specified element is not a submit button.");
        if (ownerForm(submitter) !== this) throw new DOMException("The specified element is not owned by this form element.", "NotFoundError");
      } else submitter = null;
      var ev = new global.SubmitEvent("submit", { bubbles: true, cancelable: true, submitter: submitter });
      if (dispatch(this, ev)) submitForm(this, submitter);
    },
    reset: function () {
      formElements(this).forEach(function (e) { delete e._value; delete e._checked; delete e._selected; });
      optionsOfForm(this).forEach(function (o) { delete o._selected; });
    },
    checkValidity: function () { return true; }, reportValidity: function () { return true; },
    item: function (i) { return formElements(this)[i] || null; }
  });
  function optionsOfForm(f) { return descendants(f).filter(function (e) { return e.localName === "option"; }); }

  function activate(el) {
    for (var n = el; n && n.nodeType === 1; n = n.parentNode) {
      var tag = n.localName;
      if (tag === "input") {
        if (n.disabled) return;
        var t = inputType(n), f;
        if (t === "checkbox") { n.checked = !n.checked; fire(n, "input"); fire(n, "change"); }
        else if (t === "radio") { if (!n.checked) { n.checked = true; fire(n, "input"); fire(n, "change"); } }
        else if (t === "submit" || t === "image") { f = ownerForm(n); if (f) f.requestSubmit(n); }
        return;
      }
      if (tag === "button") {
        if (n.disabled) return;
        if (n.type === "submit") { var bf = ownerForm(n); if (bf) bf.requestSubmit(n); }
        return;
      }
      if ((tag === "a" || tag === "area") && n._attrs.href !== undefined) {
        if (n._attrs.download === undefined) gotoURL(n._attrs.href);
        return;
      }
    }
  }

  // ---- FormData
  function FormData(form) {
    this._e = [];
    if (form !== undefined && form !== null) {
      if (!form || form.localName !== "form") throw new TypeError("Failed to construct 'FormData': parameter 1 is not of type 'HTMLFormElement'.");
      this._e = formEntries(form, null).map(function (e) { return [e[0], typeof e[1] === "string" ? e[1] : ""]; });
    }
  }
  methods(FormData.prototype, {
    append: function (k, v) { this._e.push([String(k), String(v)]); },
    set: function (k, v) {
      k = String(k);
      var i = -1;
      this._e = this._e.filter(function (e) { if (e[0] !== k) return true; if (i < 0) { i = 1; return true; } return false; });
      var found = false;
      this._e.forEach(function (e) { if (e[0] === k && !found) { e[1] = String(v); found = true; } });
      if (!found) this._e.push([k, String(v)]);
    },
    get: function (k) { k = String(k); for (var i = 0; i < this._e.length; i++) if (this._e[i][0] === k) return this._e[i][1]; return null; },
    getAll: function (k) { k = String(k); return this._e.filter(function (e) { return e[0] === k; }).map(function (e) { return e[1]; }); },
    has: function (k) { k = String(k); return this._e.some(function (e) { return e[0] === k; }); },
    "delete": function (k) { k = String(k); this._e = this._e.filter(function (e) { return e[0] !== k; }); },
    forEach: function (f, t) { this._e.forEach(function (e) { f.call(t, e[1], e[0]); }); },
    entries: function () { return this._e.map(function (e) { return [e[0], e[1]]; })[Symbol.iterator](); },
    keys: function () { return this._e.map(function (e) { return e[0]; })[Symbol.iterator](); },
    values: function () { return this._e.map(function (e) { return e[1]; })[Symbol.iterator](); }
  });
  hide(FormData.prototype, Symbol.iterator, FormData.prototype.entries);
  expose("FormData", FormData);

  // ======================================================================== document
  function makeDocument(tree, href, main) {
    var d = initNode(Object.create(HTMLDocument.prototype), null, 9, "#document");
    d._url = href;
    d._isMain = main;
    d.readyState = "loading";
    for (var i = 0; i < tree.c.length; i++) {
      var c = buildNode(d, tree.c[i], true);
      c.parentNode = d;
      d.childNodes.push(c);
    }
    return d;
  }
  function firstChildTag(parent, tag) {
    if (!parent) return null;
    for (var i = 0; i < parent.childNodes.length; i++) if (parent.childNodes[i].localName === tag) return parent.childNodes[i];
    return null;
  }
  def(Document.prototype, "documentElement", function () {
    for (var i = 0; i < this.childNodes.length; i++) if (this.childNodes[i].nodeType === 1) return this.childNodes[i];
    return null;
  });
  def(Document.prototype, "head", function () { return firstChildTag(this.documentElement, "head"); });
  def(Document.prototype, "body", function () { var h = this.documentElement; return firstChildTag(h, "body") || firstChildTag(h, "frameset"); },
    function (v) { var b = this.body; if (b && b !== v) this.documentElement.replaceChild(v, b); else if (!b) this.documentElement.appendChild(v); });
  def(Document.prototype, "doctype", function () { for (var i = 0; i < this.childNodes.length; i++) if (this.childNodes[i].nodeType === 10) return this.childNodes[i]; return null; });
  def(Document.prototype, "title", function () {
    var t = descendants(this).filter(function (e) { return e.localName === "title"; })[0];
    return t ? textContentOf(t).replace(/\s+/g, " ").trim() : "";
  }, function (v) {
    var t = descendants(this).filter(function (e) { return e.localName === "title"; })[0];
    if (!t) { var h = this.head; if (!h) return; t = makeElement(this, "title"); h.appendChild(t); }
    t.textContent = v;
  });
  function docList(d, tags, extra) {
    return collection(descendants(d).filter(function (e) { return tags.indexOf(e.localName) >= 0 && (!extra || extra(e)); }));
  }
  def(Document.prototype, "forms", function () { return docList(this, ["form"]); });
  def(Document.prototype, "images", function () { return docList(this, ["img"]); });
  def(Document.prototype, "scripts", function () { return docList(this, ["script"]); });
  def(Document.prototype, "links", function () { return docList(this, ["a", "area"], function (e) { return e._attrs.href !== undefined; }); });
  def(Document.prototype, "anchors", function () { return docList(this, ["a"], function (e) { return e._attrs.name !== undefined; }); });
  def(Document.prototype, "embeds", function () { return docList(this, ["embed"]); });
  def(Document.prototype, "styleSheets", function () { return []; });
  def(Document.prototype, "fonts", function () { return { ready: Promise.resolve(), check: function () { return true; }, load: function () { return Promise.resolve([]); }, addEventListener: noop }; });
  def(Document.prototype, "currentScript", function () { return this._current || null; });
  def(Document.prototype, "activeElement", function () { return this._active || this.body || null; });
  def(Document.prototype, "defaultView", function () { return this._isMain ? global : null; });
  def(Document.prototype, "location", function () { return this._isMain ? loc : null; }, function (v) { if (this._isMain) gotoURL(v); });
  def(Document.prototype, "URL", function () { return this._isMain ? curHref : this._url; });
  def(Document.prototype, "documentURI", function () { return this._isMain ? curHref : this._url; });
  def(Document.prototype, "baseURI", function () { return this._isMain ? baseHref() : this._url; });
  def(Document.prototype, "domain", function () { var u = tryURL(this._isMain ? curHref : this._url); return u ? u.hostname : ""; }, noop);
  def(Document.prototype, "referrer", function () { return ""; });
  def(Document.prototype, "cookie", function () { return this._isMain ? cookieStringFor(curHref) : ""; }, function (v) { if (this._isMain) setCookie(v); });
  def(Document.prototype, "characterSet", function () { return "UTF-8"; });
  def(Document.prototype, "charset", function () { return "UTF-8"; });
  def(Document.prototype, "inputEncoding", function () { return "UTF-8"; });
  def(Document.prototype, "contentType", function () { return "text/html"; });
  def(Document.prototype, "compatMode", function () { return "CSS1Compat"; });
  def(Document.prototype, "hidden", function () { return false; });
  def(Document.prototype, "visibilityState", function () { return "visible"; });
  def(Document.prototype, "lastModified", function () { return new Date().toString(); });
  def(Document.prototype, "designMode", function () { return "off"; }, noop);
  def(Document.prototype, "implementation", function () {
    return { hasFeature: function () { return true; }, createHTMLDocument: function () { return makeDocument({ c: [{ n: 1, t: "html", c: [{ n: 1, t: "head" }, { n: 1, t: "body" }] }] }, "about:blank", false); } };
  });
  methods(Document.prototype, {
    createElement: function (tag) {
      tag = String(tag).toLowerCase();
      if (!/^[a-z][^\s\/>]*$/.test(tag)) throw new DOMException("The tag name provided ('" + tag + "') is not a valid name.", "InvalidCharacterError");
      return makeElement(this, tag);
    },
    createElementNS: function (ns, tag) { return makeElement(this, String(tag).toLowerCase()); },
    createTextNode: function (s) { return makeText(this, String(s)); },
    createComment: function (s) { return makeComment(this, String(s)); },
    createDocumentFragment: function () { return makeFragment(this); },
    createEvent: function (type) {
      var t = String(type).toLowerCase();
      var C = /mouse/.test(t) ? global.MouseEvent : /key/.test(t) ? global.KeyboardEvent : /custom/.test(t) ? global.CustomEvent : Event;
      var ev = new C("");
      ev.initCustomEvent = function (a, b, c, d) { ev.initEvent(a, b, c); ev.detail = d; };
      ev.initMouseEvent = function (a, b, c) { ev.initEvent(a, b, c); };
      return ev;
    },
    createRange: function () {
      var self = this;
      return { setStart: noop, setEnd: noop, selectNode: noop, selectNodeContents: noop, collapse: noop, detach: noop,
        createContextualFragment: function (html) { return fragmentFromHTML(self, html, "body"); }, getBoundingClientRect: function () { return { top: 0, left: 0, width: 0, height: 0 }; } };
    },
    importNode: function (n, deep) { return cloneNode(n, !!deep, this); },
    adoptNode: function (n) { detach(n); return n; },
    getElementsByName: function (name) { return collection(descendants(this).filter(function (e) { return e._attrs.name === String(name); })); },
    elementFromPoint: function () { return null; },
    elementsFromPoint: function () { return []; },
    hasFocus: function () { return true; },
    execCommand: function () { return false; },
    queryCommandSupported: function () { return false; },
    getSelection: function () { return global.getSelection(); },
    createTreeWalker: function () { return { nextNode: function () { return null; }, currentNode: null }; },
    open: function () { return this; },
    close: noop,
    write: function () {
      var html = slice.call(arguments).join("");
      var cur = this._current, f = fragmentFromHTML(this, html, "body");
      f.childNodes.forEach(function (c) { if (c.nodeType === 1) { c._started = undefined; descendants(c).forEach(function (d) { d._started = undefined; }); } });
      if (cur && cur.parentNode) insertNodes(cur.parentNode, f, cur.nextSibling, "write");
      else if (this.body) insertNodes(this.body, f, null, "write");
    },
    writeln: function () { this.write(slice.call(arguments).join("") + "\n"); }
  });
  expose("DOMParser", function DOMParser() {});
  global.DOMParser.prototype.parseFromString = function (str, type) {
    return makeDocument(JSON.parse(go.parseDocument(String(str))), "about:blank", false);
  };
  expose("XMLSerializer", function XMLSerializer() {});
  global.XMLSerializer.prototype.serializeToString = function (n) { return serialize(n); };
  expose("NodeFilter", { SHOW_ALL: 4294967295, SHOW_ELEMENT: 1, SHOW_TEXT: 4, FILTER_ACCEPT: 1, FILTER_REJECT: 2, FILTER_SKIP: 3 });

  // ======================================================================== observers and network stubs
  ["MutationObserver", "IntersectionObserver", "ResizeObserver", "PerformanceObserver"].forEach(function (name) {
    var C = function (cb) { this._cb = cb; };
    methods(C.prototype, { observe: noop, unobserve: noop, disconnect: noop, takeRecords: function () { return []; } });
    if (name === "PerformanceObserver") C.supportedEntryTypes = [];
    expose(name, C);
  });
  expose("customElements", { define: noop, get: function () { return undefined; }, whenDefined: function () { return Promise.resolve(); }, upgrade: noop });

  function AbortSignal() { this.aborted = false; this.reason = undefined; this.onabort = null; }
  inherit(AbortSignal, EventTarget);
  methods(AbortSignal.prototype, { throwIfAborted: function () { if (this.aborted) throw this.reason; } });
  AbortSignal.abort = function (reason) { var s = new AbortSignal(); s.aborted = true; s.reason = reason === undefined ? new DOMException("signal is aborted without reason", "AbortError") : reason; return s; };
  AbortSignal.timeout = function () { return new AbortSignal(); };
  function AbortController() { this.signal = new AbortSignal(); }
  methods(AbortController.prototype, {
    abort: function (reason) {
      var s = this.signal;
      if (s.aborted) return;
      s.aborted = true;
      s.reason = reason === undefined ? new DOMException("signal is aborted without reason", "AbortError") : reason;
      dispatch(s, new Event("abort"));
    }
  });
  expose("AbortSignal", AbortSignal);
  expose("AbortController", AbortController);

  function Headers(init) {
    this._h = {};
    var self = this;
    if (init) {
      if (typeof init.forEach === "function" && !Array.isArray(init)) init.forEach(function (v, k) { self.append(k, v); });
      else if (Array.isArray(init)) init.forEach(function (p) { self.append(p[0], p[1]); });
      else Object.keys(init).forEach(function (k) { self.append(k, init[k]); });
    }
  }
  methods(Headers.prototype, {
    append: function (k, v) { k = String(k).toLowerCase(); this._h[k] = k in this._h ? this._h[k] + ", " + v : String(v); },
    set: function (k, v) { this._h[String(k).toLowerCase()] = String(v); },
    get: function (k) { k = String(k).toLowerCase(); return k in this._h ? this._h[k] : null; },
    has: function (k) { return String(k).toLowerCase() in this._h; },
    "delete": function (k) { delete this._h[String(k).toLowerCase()]; },
    forEach: function (f, t) { var h = this._h; Object.keys(h).forEach(function (k) { f.call(t, h[k], k); }); },
    entries: function () { var h = this._h; return Object.keys(h).map(function (k) { return [k, h[k]]; })[Symbol.iterator](); },
    keys: function () { return Object.keys(this._h)[Symbol.iterator](); },
    values: function () { var h = this._h; return Object.keys(h).map(function (k) { return h[k]; })[Symbol.iterator](); }
  });
  hide(Headers.prototype, Symbol.iterator, Headers.prototype.entries);
  expose("Headers", Headers);

  function Response(body, init) {
    init = init || {};
    this.status = init.status === undefined ? 200 : init.status;
    this.statusText = init.statusText === undefined ? "" : String(init.statusText);
    this.ok = this.status >= 200 && this.status < 300;
    this.headers = new Headers(init.headers);
    this.url = "";
    this.type = "basic";
    this.redirected = false;
    this.bodyUsed = false;
    this.body = null;
    this._text = body === null || body === undefined ? "" : String(body);
  }
  methods(Response.prototype, {
    text: function () { return Promise.resolve(this._text); },
    json: function () { var t = this._text; return new Promise(function (res, rej) { try { res(JSON.parse(t)); } catch (e) { rej(e); } }); },
    arrayBuffer: function () { return Promise.resolve(new TextEncoder().encode(this._text).buffer); },
    blob: function () { return Promise.resolve(new global.Blob([this._text])); },
    formData: function () { return Promise.resolve(new FormData()); },
    clone: function () { return new Response(this._text, { status: this.status, statusText: this.statusText }); }
  });
  expose("Response", Response);
  function Request(input, init) {
    init = init || {};
    this.url = typeof input === "string" ? input : input && input.url ? input.url : String(input);
    this.method = String(init.method || (input && input.method) || "GET").toUpperCase();
    this.headers = new Headers(init.headers || (input && input.headers));
    this.body = init.body === undefined ? null : init.body;
    this.signal = init.signal || null;
    this.credentials = init.credentials || "same-origin";
    this.mode = init.mode || "cors";
  }
  methods(Request.prototype, { clone: function () { return new Request(this); }, text: function () { return Promise.resolve(""); } });
  expose("Request", Request);
  // No network: every request from the page itself is answered with an empty 204.
  expose("fetch", function () {
    return new Promise(function (resolve) { resolve(new Response(null, { status: 204 })); });
  });
  function XMLHttpRequest() {
    this.readyState = 0; this.status = 0; this.statusText = ""; this.responseText = ""; this.response = ""; this.responseURL = "";
    this.responseType = ""; this.timeout = 0; this.withCredentials = false; this.upload = new EventTarget();
    this.onreadystatechange = null; this.onload = null; this.onerror = null; this.onloadend = null; this.onabort = null;
  }
  inherit(XMLHttpRequest, EventTarget);
  XMLHttpRequest.UNSENT = 0; XMLHttpRequest.OPENED = 1; XMLHttpRequest.HEADERS_RECEIVED = 2; XMLHttpRequest.LOADING = 3; XMLHttpRequest.DONE = 4;
  methods(XMLHttpRequest.prototype, {
    open: function (m, u) { this._url = String(u); this.readyState = 1; dispatch(this, new Event("readystatechange")); },
    setRequestHeader: noop, overrideMimeType: noop,
    getResponseHeader: function () { return null; }, getAllResponseHeaders: function () { return ""; },
    abort: function () { this._aborted = true; this.readyState = 0; },
    send: function () {
      var x = this;
      global.setTimeout(function () {
        if (x._aborted) return;
        x.readyState = 4; x.status = 204; x.statusText = "No Content"; x.responseURL = x._url || "";
        dispatch(x, new Event("readystatechange"));
        dispatch(x, new global.ProgressEvent("load"));
        dispatch(x, new global.ProgressEvent("loadend"));
      }, 0);
    }
  });
  expose("XMLHttpRequest", XMLHttpRequest);
  expose("WebSocket", function WebSocket() { throw new DOMException("WebSocket is not available.", "SecurityError"); });
  expose("Blob", function Blob(parts, opts) {
    this._t = (parts || []).map(String).join("");
    this.size = this._t.length;
    this.type = opts && opts.type ? String(opts.type) : "";
  });
  methods(global.Blob.prototype, {
    text: function () { return Promise.resolve(this._t); },
    arrayBuffer: function () { return Promise.resolve(new TextEncoder().encode(this._t).buffer); },
    slice: function () { return new global.Blob([this._t]); }
  });
  global.URL.createObjectURL = function () { return "blob:" + (tryURL(curHref) ? tryURL(curHref).origin : "null") + "/00000000-0000-4000-8000-000000000000"; };
  global.URL.revokeObjectURL = noop;
  expose("postMessage", function (msg) {
    global.setTimeout(function () { dispatch(global, new global.MessageEvent("message", { data: msg, origin: tryURL(curHref) ? tryURL(curHref).origin : "", source: global })); }, 0);
  });
  expose("getComputedStyle", function (el) {
    return new Proxy({}, {
      get: function (t, p) {
        if (typeof p !== "string") return undefined;
        if (p === "getPropertyValue") return function (k) { return k === "display" ? "block" : k === "visibility" ? "visible" : ""; };
        if (p === "display") return "block";
        if (p === "visibility") return "visible";
        if (p === "length") return 0;
        return "";
      },
      has: function () { return true; }
    });
  });

  // ======================================================================== window and boot
  expose("window", global); expose("self", global); expose("top", global); expose("parent", global); expose("frames", global);
  expose("frameElement", null);
  expose("origin", (tryURL(curHref) || { origin: "null" }).origin);
  var tree = JSON.parse(go.tree);
  doc = makeDocument(tree, curHref, true);
  Object.defineProperty(global, "document", { value: doc, writable: false, configurable: true, enumerable: true });
  expose("Window", function Window() {});
  expose("HTMLCollection", Array);
  expose("NodeList", Array);
  expose("NamedNodeMap", Array);
  expose("DOMTokenList", function DOMTokenList() {});
  expose("CSSStyleDeclaration", function CSSStyleDeclaration() {});
  expose("StyleSheet", function StyleSheet() {});
  expose("FileReader", function FileReader() {});
  expose("File", function File() {});
  expose("DOMRect", function DOMRect(x, y, w, h) { this.x = x || 0; this.y = y || 0; this.width = w || 0; this.height = h || 0; });
  expose("Range", function Range() {});
  expose("Selection", function Selection() {});
  expose("TreeWalker", function TreeWalker() {});
  expose("XPathResult", function XPathResult() {});
  global.window.event = undefined;

  var started = false;
  function boot() {
    if (started) return;
    started = true;
    doc.forms.forEach(refreshNames);
    // Elements with an id are also global variables, until a script declares its own.
    descendants(doc).forEach(function (e) {
      var id = e._attrs.id;
      if (!id || !/^[A-Za-z_$][\w$]*$/.test(id) || id in global) return;
      Object.defineProperty(global, id, {
        get: function () { return doc.getElementById(id) || undefined; },
        set: function (v) { Object.defineProperty(global, id, { value: v, writable: true, configurable: true, enumerable: true }); },
        configurable: true, enumerable: false
      });
    });
    // <meta http-equiv="refresh">: only a page that leaves within the time limit matters.
    descendants(doc).forEach(function (m) {
      if (m.localName !== "meta" || (m._attrs["http-equiv"] || "").toLowerCase() !== "refresh") return;
      var r = /^\s*(\d+(?:\.\d+)?)\s*(?:[;,]\s*(?:url\s*=\s*)?['"]?([^'"]*)['"]?)?/i.exec(m._attrs.content || "");
      if (!r) return;
      var target = r[2] ? r[2].trim() : "";
      global.setTimeout(function () { if (target) gotoURL(target); else navigate("GET", stripHash(curHref)); }, Number(r[1]) * 1000);
    });
    // Inline scripts, in document order. A script that an earlier one removed does not run.
    var scripts = descendants(doc).filter(function (e) { return e.localName === "script"; });
    scripts.forEach(function (s) {
      if (!isConnected(s)) return;
      s._started = undefined;
      try { runScriptElement(s); } catch (e) { reportError(e); }
    });
    doc.readyState = "interactive";
    dispatch(doc, new Event("readystatechange"));
    dispatch(doc, new Event("DOMContentLoaded", { bubbles: true }));
    global.setTimeout(function () {
      doc.readyState = "complete";
      dispatch(doc, new Event("readystatechange"));
      dispatch(global, new Event("load"));
      dispatch(global, new global.PageTransitionEvent("pageshow", { persisted: false }));
    }, 0);
  }
  hide(go, "boot", boot);
})(globalThis, __go);
