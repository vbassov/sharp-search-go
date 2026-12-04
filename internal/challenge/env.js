// Browser environment that does not need the DOM: console, timers, base64, text coding, crypto,
// performance, storage, navigator, screen, Intl and small stubs. Loaded before dom.js.
(function (global, go) {
  "use strict";
  var hasOwn = Object.prototype.hasOwnProperty;
  var slice = Array.prototype.slice;

  function hide(o, k, v) {
    Object.defineProperty(o, k, { value: v, writable: true, configurable: true, enumerable: false });
    return v;
  }
  function expose(k, v) { return hide(global, k, v); }
  function inherit(Child, Parent) {
    Child.prototype = Object.create(Parent.prototype, { constructor: { value: Child, writable: true, configurable: true } });
  }
  function accessors(proto, map) {
    Object.keys(map).forEach(function (k) {
      var v = map[k];
      Object.defineProperty(proto, k, { get: function () { return v; }, configurable: true, enumerable: true });
    });
  }

  // ---- console: silent, and stdout carries only the answer.
  var noop = function () {};
  var con = {};
  ["log", "info", "warn", "error", "debug", "trace", "dir", "dirxml", "table", "group", "groupCollapsed", "groupEnd",
    "time", "timeEnd", "timeLog", "count", "countReset", "assert", "clear", "profile", "profileEnd", "timeStamp"]
    .forEach(function (k) { con[k] = noop; });
  expose("console", con);

  // ---- DOMException
  var CODES = { IndexSizeError: 1, HierarchyRequestError: 3, WrongDocumentError: 4, InvalidCharacterError: 5,
    NoModificationAllowedError: 7, NotFoundError: 8, NotSupportedError: 9, InvalidStateError: 11, SyntaxError: 12,
    InvalidModificationError: 13, NamespaceError: 14, InvalidAccessError: 15, SecurityError: 18, NetworkError: 19,
    AbortError: 20, URLMismatchError: 21, QuotaExceededError: 22, TimeoutError: 23, DataCloneError: 25 };
  function DOMException(message, name) {
    this.message = message === undefined ? "" : String(message);
    this.name = name === undefined ? "Error" : String(name);
    this.code = CODES[this.name] || 0;
  }
  inherit(DOMException, Error);
  expose("DOMException", DOMException);

  function reportError(e) {
    try {
      if (typeof global.onerror === "function") global.onerror(String(e && e.message !== undefined ? e.message : e), "", 0, 0, e);
    } catch (ignored) { /* a broken error handler is not worth reporting */ }
  }
  hide(go, "reportError", reportError);
  expose("reportError", reportError);

  // ---- Timers on the Go event loop. Ids are numbers, as in browsers.
  var nativeSetTimeout = global.setTimeout, nativeSetInterval = global.setInterval;
  var nativeClearTimeout = global.clearTimeout, nativeClearInterval = global.clearInterval;
  var timerSeq = 0, timers = {};
  function schedule(repeat) {
    return function (fn, delay) {
      var args = slice.call(arguments, 2), cb = fn;
      if (typeof cb === "string") {
        var code = cb;
        cb = function () { go.runScript(code); };
      } else if (typeof cb !== "function") {
        return 0;
      }
      var d = Number(delay);
      if (!(d > 0)) d = 0;
      if (d > 2147483647) d = 2147483647;
      var id = ++timerSeq;
      var run = function () {
        if (!repeat) delete timers[id];
        try { cb.apply(global, args); } catch (e) { reportError(e); }
      };
      timers[id] = { t: (repeat ? nativeSetInterval : nativeSetTimeout)(run, d), repeat: repeat };
      return id;
    };
  }
  function clear(id) {
    var rec = timers[id];
    if (!rec) return;
    delete timers[id];
    (rec.repeat ? nativeClearInterval : nativeClearTimeout)(rec.t);
  }
  expose("setTimeout", schedule(false));
  expose("setInterval", schedule(true));
  expose("clearTimeout", clear);
  expose("clearInterval", clear);
  delete global.setImmediate;
  delete global.clearImmediate;
  var setTimeoutFn = global.setTimeout;
  expose("queueMicrotask", function (fn) {
    if (typeof fn !== "function") throw new TypeError("The callback provided as parameter 1 is not a function.");
    Promise.resolve().then(function () { try { fn(); } catch (e) { reportError(e); } });
  });
  expose("requestAnimationFrame", function (fn) {
    return setTimeoutFn(function () { fn(go.now()); }, 16);
  });
  expose("cancelAnimationFrame", clear);
  expose("requestIdleCallback", function (fn) {
    return setTimeoutFn(function () { fn({ didTimeout: false, timeRemaining: function () { return 50; } }); }, 1);
  });
  expose("cancelIdleCallback", clear);

  // ---- base64
  expose("btoa", function (s) {
    var r = go.b64enc(String(s));
    if (r === null) throw new DOMException("The string to be encoded contains characters outside of the Latin1 range.", "InvalidCharacterError");
    return r;
  });
  expose("atob", function (s) {
    var r = go.b64dec(String(s));
    if (r === null) throw new DOMException("The string to be decoded is not correctly encoded.", "InvalidCharacterError");
    return r;
  });

  // ---- Bytes
  function bytesOf(v) {
    if (v === undefined || v === null) return new ArrayBuffer(0);
    if (ArrayBuffer.isView(v)) return v.buffer.slice(v.byteOffset, v.byteOffset + v.byteLength);
    if (v instanceof ArrayBuffer) return v;
    throw new TypeError("The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.");
  }
  hide(go, "bytesOf", bytesOf);

  function TextEncoder() {}
  TextEncoder.prototype.encoding = "utf-8";
  TextEncoder.prototype.encode = function (s) { return new Uint8Array(go.utf8encode(s === undefined ? "" : String(s))); };
  TextEncoder.prototype.encodeInto = function (s, dest) {
    var b = new Uint8Array(go.utf8encode(String(s)));
    var n = Math.min(b.length, dest.length);
    for (var i = 0; i < n; i++) dest[i] = b[i];
    return { read: String(s).length, written: n };
  };
  expose("TextEncoder", TextEncoder);

  function TextDecoder(label, opts) {
    var l = label === undefined ? "utf-8" : String(label).trim().toLowerCase();
    var map = { "utf-8": "utf-8", "utf8": "utf-8", "unicode-1-1-utf-8": "utf-8", "latin1": "windows-1252", "iso-8859-1": "windows-1252",
      "windows-1252": "windows-1252", "ascii": "windows-1252", "us-ascii": "windows-1252", "utf-16le": "utf-16le", "utf-16": "utf-16le" };
    if (!hasOwn.call(map, l)) throw new RangeError("The encoding label provided ('" + label + "') is invalid.");
    this.encoding = map[l];
    this.fatal = !!(opts && opts.fatal);
    this.ignoreBOM = !!(opts && opts.ignoreBOM);
  }
  TextDecoder.prototype.decode = function (buf) {
    var r = go.decode(bytesOf(buf), this.encoding, this.fatal, this.ignoreBOM);
    if (r === null) throw new TypeError("The encoded data was not valid for encoding " + this.encoding);
    return r;
  };
  expose("TextDecoder", TextDecoder);

  // ---- crypto
  function randomBytes(n) { return new Uint8Array(go.random(n)); }
  var subtle = {
    digest: function (alg, data) {
      return new Promise(function (resolve, reject) {
        var name = typeof alg === "string" ? alg : alg && alg.name;
        var out = go.digest(String(name), bytesOf(data));
        if (out === null) reject(new DOMException("Unrecognized algorithm name", "NotSupportedError"));
        else resolve(out);
      });
    }
  };
  var cryptoObj = {
    subtle: subtle,
    getRandomValues: function (arr) {
      if (!ArrayBuffer.isView(arr) || arr instanceof Float32Array || arr instanceof Float64Array) {
        throw new DOMException("The data argument must be an integer-type TypedArray.", "TypeMismatchError");
      }
      if (arr.byteLength > 65536) throw new DOMException("The ArrayBufferView's byte length exceeds the number of bytes of entropy available via this API (65536).", "QuotaExceededError");
      new Uint8Array(arr.buffer, arr.byteOffset, arr.byteLength).set(randomBytes(arr.byteLength));
      return arr;
    },
    randomUUID: function () {
      var b = randomBytes(16);
      b[6] = (b[6] & 15) | 64;
      b[8] = (b[8] & 63) | 128;
      var h = [];
      for (var i = 0; i < 16; i++) h.push((b[i] + 256).toString(16).slice(1));
      return h.slice(0, 4).join("") + "-" + h.slice(4, 6).join("") + "-" + h.slice(6, 8).join("") + "-" + h.slice(8, 10).join("") + "-" + h.slice(10).join("");
    }
  };
  expose("crypto", cryptoObj);
  expose("Crypto", function Crypto() {});
  expose("SubtleCrypto", function SubtleCrypto() {});

  // ---- performance
  var origin = Date.now();
  var perf = {
    now: function () { return go.now(); },
    timeOrigin: origin,
    mark: function (name) { return { name: String(name), entryType: "mark", startTime: go.now(), duration: 0 }; },
    measure: function (name) { return { name: String(name), entryType: "measure", startTime: 0, duration: go.now() }; },
    clearMarks: noop, clearMeasures: noop, clearResourceTimings: noop, setResourceTimingBufferSize: noop,
    getEntries: function () { return []; }, getEntriesByType: function () { return []; }, getEntriesByName: function () { return []; },
    toJSON: function () { return { timeOrigin: origin }; },
    timing: { navigationStart: origin, fetchStart: origin, domainLookupStart: origin, domainLookupEnd: origin, connectStart: origin,
      connectEnd: origin, requestStart: origin, responseStart: origin, responseEnd: origin, domLoading: origin, domInteractive: origin,
      domContentLoadedEventStart: origin, domContentLoadedEventEnd: origin, domComplete: origin, loadEventStart: origin, loadEventEnd: origin },
    navigation: { type: 0, redirectCount: 0 },
    memory: { jsHeapSizeLimit: 2147483648, totalJSHeapSize: 10000000, usedJSHeapSize: 10000000 }
  };
  expose("performance", perf);
  expose("Performance", function Performance() {});

  // ---- Storage
  function Storage() {}
  function makeStorage() {
    var data = {}, keys = [];
    var api = {
      getItem: function (k) { k = String(k); return hasOwn.call(data, k) ? data[k] : null; },
      setItem: function (k, v) { k = String(k); if (!hasOwn.call(data, k)) keys.push(k); data[k] = String(v); },
      removeItem: function (k) { k = String(k); if (hasOwn.call(data, k)) { delete data[k]; keys.splice(keys.indexOf(k), 1); } },
      clear: function () { data = {}; keys = []; },
      key: function (i) { return i >= 0 && i < keys.length ? keys[i] : null; }
    };
    return new Proxy(Object.create(Storage.prototype), {
      get: function (t, p) {
        if (typeof p !== "string") return t[p];
        if (p === "length") return keys.length;
        if (hasOwn.call(api, p)) return api[p];
        return hasOwn.call(data, p) ? data[p] : undefined;
      },
      set: function (t, p, v) { if (typeof p === "string") api.setItem(p, v); return true; },
      deleteProperty: function (t, p) { if (typeof p === "string") api.removeItem(p); return true; },
      has: function (t, p) { return typeof p === "string" && (hasOwn.call(data, p) || p === "length" || hasOwn.call(api, p)); },
      ownKeys: function () { return keys.slice(); },
      getOwnPropertyDescriptor: function (t, p) {
        if (typeof p === "string" && hasOwn.call(data, p)) return { value: data[p], enumerable: true, configurable: true, writable: true };
        return undefined;
      }
    });
  }
  expose("Storage", Storage);
  expose("localStorage", makeStorage());
  expose("sessionStorage", makeStorage());

  // ---- navigator, screen and friends
  var UA = go.ua;
  function Navigator() {}
  var plugins = ["PDF Viewer", "Chrome PDF Viewer", "Chromium PDF Viewer", "Microsoft Edge PDF Viewer", "WebKit built-in PDF"].map(function (n) {
    return { name: n, filename: "internal-pdf-viewer", description: "Portable Document Format", length: 0 };
  });
  plugins.item = function (i) { return plugins[i] || null; };
  plugins.namedItem = function (n) { return plugins.filter(function (p) { return p.name === n; })[0] || null; };
  plugins.refresh = noop;
  var mimeTypes = [{ type: "application/pdf", suffixes: "pdf", description: "Portable Document Format" },
    { type: "text/pdf", suffixes: "pdf", description: "Portable Document Format" }];
  mimeTypes.item = function (i) { return mimeTypes[i] || null; };
  mimeTypes.namedItem = function (n) { return mimeTypes.filter(function (m) { return m.type === n; })[0] || null; };
  accessors(Navigator.prototype, {
    userAgent: UA, appVersion: UA.replace(/^Mozilla\//, ""), appName: "Netscape", appCodeName: "Mozilla", product: "Gecko", productSub: "20030107",
    vendor: "Google Inc.", vendorSub: "", platform: "Win32", language: "en-US", languages: Object.freeze(["en-US", "en"]),
    webdriver: false, cookieEnabled: true, onLine: true, doNotTrack: null, hardwareConcurrency: 8, deviceMemory: 8, maxTouchPoints: 0,
    pdfViewerEnabled: true, plugins: plugins, mimeTypes: mimeTypes, javaEnabled: undefined
  });
  var nav = new Navigator();
  hide(Navigator.prototype, "javaEnabled", function () { return false; });
  hide(Navigator.prototype, "sendBeacon", function () { return true; });
  hide(Navigator.prototype, "vibrate", function () { return false; });
  hide(Navigator.prototype, "getBattery", function () { return Promise.resolve({ charging: true, level: 1, chargingTime: 0, dischargingTime: Infinity }); });
  hide(Navigator.prototype, "permissions", { query: function () { return Promise.resolve({ state: "prompt", onchange: null }); } });
  hide(Navigator.prototype, "connection", { effectiveType: "4g", rtt: 50, downlink: 10, saveData: false });
  hide(Navigator.prototype, "userAgentData", {
    brands: [{ brand: "Chromium", version: "131" }, { brand: "Not_A Brand", version: "24" }, { brand: "Google Chrome", version: "131" }],
    mobile: false, platform: "Windows",
    getHighEntropyValues: function () { return Promise.resolve({ architecture: "x86", bitness: "64", platform: "Windows", platformVersion: "10.0.0", mobile: false }); }
  });
  expose("Navigator", Navigator);
  expose("navigator", nav);

  function Screen() {}
  accessors(Screen.prototype, { width: 1920, height: 1080, availWidth: 1920, availHeight: 1040, availLeft: 0, availTop: 0, colorDepth: 24, pixelDepth: 24 });
  hide(Screen.prototype, "orientation", { type: "landscape-primary", angle: 0 });
  expose("Screen", Screen);
  expose("screen", new Screen());

  expose("chrome", { runtime: {}, app: { isInstalled: false }, loadTimes: function () { return {}; }, csi: function () { return {}; } });
  function Notification() {}
  Notification.permission = "default";
  Notification.requestPermission = function () { return Promise.resolve("default"); };
  expose("Notification", Notification);

  var viewport = { innerWidth: 1920, innerHeight: 947, outerWidth: 1920, outerHeight: 1040, devicePixelRatio: 1, scrollX: 0, scrollY: 0,
    pageXOffset: 0, pageYOffset: 0, screenX: 0, screenY: 0, screenLeft: 0, screenTop: 0, isSecureContext: true, closed: false, length: 0,
    opener: null, name: "", status: "", offscreenBuffering: true };
  Object.keys(viewport).forEach(function (k) {
    Object.defineProperty(global, k, { value: viewport[k], writable: true, configurable: true, enumerable: true });
  });
  ["alert", "close", "focus", "blur", "print", "stop", "scroll", "scrollTo", "scrollBy", "moveTo", "resizeTo", "moveBy", "resizeBy"].forEach(function (k) {
    expose(k, noop);
  });
  expose("confirm", function () { return false; });
  expose("prompt", function () { return null; });
  expose("open", function () { return null; });
  expose("matchMedia", function (q) {
    return { matches: false, media: String(q), onchange: null, addListener: noop, removeListener: noop, addEventListener: noop, removeEventListener: noop, dispatchEvent: function () { return true; } };
  });
  expose("getSelection", function () {
    return { rangeCount: 0, isCollapsed: true, type: "None", toString: function () { return ""; }, removeAllRanges: noop, addRange: noop, empty: noop, collapse: noop };
  });
  expose("CSS", { supports: function () { return false; }, escape: function (s) { return String(s).replace(/([^\w\-\u0080-￿])/g, "\\$1"); } });

  // ---- URL: the runtime's class resolves relative paths wrongly, so Go resolves the reference first.
  var NativeURL = global.URL;
  function URL(u, base) {
    u = String(u);
    if (base !== undefined) {
      var abs = go.resolve(u, String(base));
      if (abs === null) throw new TypeError("Failed to construct 'URL': Invalid URL");
      u = abs;
    }
    return new NativeURL(u);
  }
  URL.prototype = NativeURL.prototype;
  URL.canParse = function (u, base) { try { return !!new URL(u, base); } catch (e) { return false; } };
  expose("URL", URL);

  // ---- structuredClone
  expose("structuredClone", function (value) {
    var seen = new Map();
    function copy(v) {
      if (v === null || typeof v !== "object") {
        if (typeof v === "function" || typeof v === "symbol") throw new DOMException("The object could not be cloned.", "DataCloneError");
        return v;
      }
      if (seen.has(v)) return seen.get(v);
      var out;
      if (v instanceof Date) return new Date(v.getTime());
      if (v instanceof RegExp) return new RegExp(v.source, v.flags);
      if (Array.isArray(v)) { out = []; seen.set(v, out); v.forEach(function (x, i) { out[i] = copy(x); }); return out; }
      if (v instanceof Map) { out = new Map(); seen.set(v, out); v.forEach(function (x, k) { out.set(copy(k), copy(x)); }); return out; }
      if (v instanceof Set) { out = new Set(); seen.set(v, out); v.forEach(function (x) { out.add(copy(x)); }); return out; }
      if (v instanceof ArrayBuffer) return v.slice(0);
      if (ArrayBuffer.isView(v)) return new v.constructor(v);
      out = {};
      seen.set(v, out);
      Object.keys(v).forEach(function (k) { out[k] = copy(v[k]); });
      return out;
    }
    return copy(value);
  });

  // ---- Intl: goja has none, and fingerprinting scripts read it.
  function plain(name, extra) {
    function C() { if (!(this instanceof C)) return new C(); }
    Object.keys(extra).forEach(function (k) { C.prototype[k] = extra[k]; });
    C.supportedLocalesOf = function () { return ["en-US"]; };
    return C;
  }
  if (typeof global.Intl === "undefined") {
    expose("Intl", {
      DateTimeFormat: plain("DateTimeFormat", {
        resolvedOptions: function () { return { locale: "en-US", calendar: "gregory", numberingSystem: "latn", timeZone: "UTC" }; },
        format: function (d) { return (d === undefined ? new Date() : new Date(d)).toISOString(); },
        formatToParts: function () { return []; }
      }),
      NumberFormat: plain("NumberFormat", {
        resolvedOptions: function () { return { locale: "en-US", numberingSystem: "latn", style: "decimal" }; },
        format: function (n) { return String(n); }
      }),
      Collator: plain("Collator", {
        resolvedOptions: function () { return { locale: "en-US", usage: "sort", sensitivity: "variant" }; },
        compare: function (a, b) { a = String(a); b = String(b); return a < b ? -1 : a > b ? 1 : 0; }
      }),
      PluralRules: plain("PluralRules", { resolvedOptions: function () { return { locale: "en-US" }; }, select: function (n) { return n === 1 ? "one" : "other"; } }),
      RelativeTimeFormat: plain("RelativeTimeFormat", { format: function (v, u) { return v + " " + u; } }),
      ListFormat: plain("ListFormat", { format: function (l) { return Array.prototype.join.call(l, ", "); } }),
      getCanonicalLocales: function (l) { return l === undefined ? [] : [].concat(l); },
      supportedValuesOf: function () { return []; }
    });
  }

  // ---- Unavailable in a bare goja runtime but expected on pages
  if (typeof global.WeakRef === "undefined") {
    expose("WeakRef", function WeakRef(t) { this._t = t; });
    global.WeakRef.prototype.deref = function () { return this._t; };
  }
})(globalThis, __go);
