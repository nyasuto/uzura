// URLSearchParams, URL and FormData.

class PairList {
  constructor() { Object.defineProperty(this, internal, { value: { pairs: [], changed() {} } }); }
  get(name) {
    const pair = this[internal].pairs.find((p) => p[0] === String(name));
    return pair ? pair[1] : null;
  }
  getAll(name) { return this[internal].pairs.filter((p) => p[0] === String(name)).map((p) => p[1]); }
  has(name) { return this[internal].pairs.some((p) => p[0] === String(name)); }
  append(name, value) {
    this[internal].pairs.push([String(name), String(value)]);
    this[internal].changed();
  }
  set(name, value) {
    const state = this[internal];
    const at = state.pairs.findIndex((p) => p[0] === String(name));
    if (at < 0) return this.append(name, value);
    state.pairs[at][1] = String(value);
    state.pairs = state.pairs.filter((p, i) => i <= at || p[0] !== String(name));
    state.changed();
  }
  delete(name) {
    const state = this[internal];
    state.pairs = state.pairs.filter((p) => p[0] !== String(name));
    state.changed();
  }
  forEach(fn, self) { for (const [name, value] of this) fn.call(self, value, name, this); }
  entries() { return this[internal].pairs.map((p) => p.slice())[Symbol.iterator](); }
  keys() { return this[internal].pairs.map((p) => p[0])[Symbol.iterator](); }
  values() { return this[internal].pairs.map((p) => p[1])[Symbol.iterator](); }
  [Symbol.iterator]() { return this.entries(); }
}

function parseQuery(text) {
  return text.replace(/^\?/, "").split("&").filter(Boolean).map((part) => {
    const at = part.indexOf("=");
    const pair = at < 0 ? [part, ""] : [part.slice(0, at), part.slice(at + 1)];
    return pair.map(native.unescapeQuery);
  });
}

class URLSearchParams extends PairList {
  constructor(init = "") {
    super();
    const state = this[internal];
    if (init !== null && typeof init === "object") {
      const pairs = typeof init[Symbol.iterator] === "function" ? init : Object.entries(init);
      for (const [name, value] of pairs) this.append(name, value);
    } else {
      state.pairs = parseQuery(String(init));
    }
  }
  get size() { return this[internal].pairs.length; }
  sort() {
    this[internal].pairs.sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0));
    this[internal].changed();
  }
  toString() { return this[internal].pairs.map((p) => p.map(native.escapeQuery).join("=")).join("&"); }
  get [Symbol.toStringTag]() { return "URLSearchParams"; }
}

class FormData extends PairList {
  constructor(form, submitter) {
    super();
    if (form !== undefined) this[internal].pairs = native.formEntries(form, submitter).map((p) => [p[0], p[1]]);
  }
  get [Symbol.toStringTag]() { return "FormData"; }
}

class URL {
  constructor(url, base) {
    const parts = native.parseURL(String(url), base === undefined ? undefined : String(base));
    if (!parts) throw new TypeError(`Invalid URL: ${url}`);
    const params = new URLSearchParams(parts.search);
    Object.defineProperty(this, internal, { value: Object.assign({}, parts, { params }) });
    params[internal].changed = () => {
      const query = params.toString();
      this[internal].search = query ? "?" + query : "";
    };
  }
  static canParse(url, base) { return native.parseURL(String(url), base === undefined ? undefined : String(base)) !== null; }
  static parse(url, base) { return URL.canParse(url, base) ? new URL(url, base) : null; }
  get searchParams() { return this[internal].params; }
  get host() { return this.hostname + (this.port ? ":" + this.port : ""); }
  set host(value) { [this.hostname, this.port = ""] = String(value).split(":"); }
  get origin() { return /^https?:$/.test(this.protocol) ? this.protocol + "//" + this.host : "null"; }
  get search() { return this[internal].search; }
  set search(value) {
    const s = this[internal];
    value = String(value).replace(/^\?/, "");
    s.params[internal].pairs = parseQuery(value);
    s.search = value ? "?" + value : "";
  }
  get hash() { return this[internal].hash; }
  set hash(value) {
    value = String(value).replace(/^#/, "");
    this[internal].hash = value ? "#" + value : "";
  }
  get href() {
    const s = this[internal];
    if (s.opaque) return s.protocol + s.pathname + s.search + s.hash;
    const user = s.username ? s.username + (s.password ? ":" + s.password : "") + "@" : "";
    return s.protocol + "//" + user + this.host + s.pathname + s.search + s.hash;
  }
  set href(value) {
    const next = new URL(value);
    const params = this[internal].params;
    params[internal].pairs = next[internal].params[internal].pairs;
    Object.assign(this[internal], next[internal], { params });
  }
  toString() { return this.href; }
  toJSON() { return this.href; }
  get [Symbol.toStringTag]() { return "URL"; }
}
for (const name of ["protocol", "username", "password", "hostname", "port", "pathname"]) {
  Object.defineProperty(URL.prototype, name, {
    configurable: true, enumerable: true,
    get() { return this[internal][name]; },
    set(value) {
      value = String(value);
      if (name === "protocol") value = value.replace(/:?$/, ":");
      if (name === "pathname") value = encodeURI(decodeURI(value)).replace(/^\/?/, "/").replace(/[?#]/g, encodeURIComponent);
      this[internal][name] = value;
    },
  });
}
