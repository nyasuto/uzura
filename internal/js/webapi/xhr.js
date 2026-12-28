// XMLHttpRequest, built on Request and Headers.

const states = { UNSENT: 0, OPENED: 1, HEADERS_RECEIVED: 2, LOADING: 3, DONE: 4 };

class XMLHttpRequest extends Emitter {
  constructor() {
    super();
    for (const name of ["readystatechange", "loadstart", "progress", "load", "error", "abort", "timeout", "loadend"]) {
      this["on" + name] = null;
    }
    this.timeout = 0;
    this.withCredentials = false;
    this.responseType = "";
    this.upload = new Emitter();
    Object.assign(this[internal], { readyState: 0, status: 0, statusText: "", url: "", headers: null, body: null, run: null });
  }
  get readyState() { return this[internal].readyState; }
  get status() { return this[internal].status; }
  get statusText() { return this[internal].statusText; }
  get responseURL() { return this[internal].url; }
  get responseText() {
    if (this.responseType !== "" && this.responseType !== "text") {
      throw new DOMException("responseText is only available for text responses", "InvalidStateError");
    }
    const s = this[internal];
    return s.body ? native.decode(s.body, (s.headers && s.headers.get("content-type")) || "") : "";
  }
  get response() {
    const s = this[internal];
    if (this.responseType === "" || this.responseType === "text") return this.responseText;
    if (s.readyState !== 4 || !s.body) return null;
    if (this.responseType === "arraybuffer") return s.body;
    if (this.responseType !== "json") return null;
    if (s.json === undefined) {
      try { s.json = JSON.parse(native.decode(s.body, "")); } catch (e) { s.json = null; }
    }
    return s.json;
  }
  get responseXML() { return null; }
  open(method, url, async = true) {
    if (!async) throw new DOMException("Synchronous requests are not supported", "InvalidAccessError");
    const s = this[internal];
    s.run = null;
    if (s.cancel) s.cancel();
    const req = new Request(String(url), { method });
    Object.assign(s, {
      method: req.method, target: req.url, sent: new Headers(), status: 0, statusText: "", url: "",
      headers: null, body: null, json: undefined, readyState: 1,
    });
    emit(this, "readystatechange");
  }
  setRequestHeader(name, value) {
    const s = this[internal];
    if (s.readyState !== 1 || s.run) throw new DOMException("The request is not open", "InvalidStateError");
    s.sent.append(name, value);
  }
  send(body) {
    const s = this[internal];
    if (s.readyState !== 1 || s.run) throw new DOMException("The request is not open", "InvalidStateError");
    const { bytes, type } = s.method === "GET" || s.method === "HEAD" ? {} : extractBody(body);
    if (type && !s.sent.has("content-type")) s.sent.set("content-type", type);

    const run = (s.run = {});
    const credentials = this.withCredentials ? "include" : "same-origin";
    const timer = this.timeout > 0 ? setTimeout(() => { if (s.run === run) this[internal].fail("timeout"); }, this.timeout) : 0;
    s.cancel = native.send(s.method, s.target, sentHeaders(s.sent), bytes, credentials, (err, r) => {
      clearTimeout(timer);
      if (s.run !== run) return;
      if (err !== null) return s.fail("error");
      Object.assign(s, { status: r.status, statusText: r.statusText, url: r.url, headers: new Headers(r.headers) });
      s.readyState = 2;
      emit(this, "readystatechange");
      if (s.run !== run) return;
      s.readyState = 3;
      s.body = r.body;
      emit(this, "readystatechange");
      if (s.run !== run) return;
      s.readyState = 4;
      s.run = null;
      const progress = { lengthComputable: true, loaded: r.body.byteLength, total: r.body.byteLength };
      emit(this, "readystatechange");
      emit(this, "progress", progress);
      emit(this, "load", progress);
      emit(this, "loadend", progress);
    });
    s.fail = (type) => {
      clearTimeout(timer);
      s.run = null;
      s.cancel();
      Object.assign(s, { readyState: 4, status: 0, statusText: "", url: "", headers: null, body: null });
      emit(this, "readystatechange");
      emit(this, type);
      emit(this, "loadend");
    };
    emit(this, "loadstart");
  }
  abort() {
    const s = this[internal];
    if (s.run) s.fail("abort");
    if (s.readyState === 4) s.readyState = 0;
  }
  getResponseHeader(name) { return this[internal].headers ? this[internal].headers.get(name) : null; }
  getAllResponseHeaders() {
    return this[internal].headers ? [...this[internal].headers].map(([n, v]) => `${n}: ${v}\r\n`).join("") : "";
  }
  overrideMimeType() {}
}
Object.assign(XMLHttpRequest, states);
Object.assign(XMLHttpRequest.prototype, states);
