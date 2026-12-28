// Request, Response and fetch.

// extractBody returns the bytes of a body and the content type it implies.
function extractBody(body) {
  if (body === undefined || body === null) return { bytes: null, type: null };
  if (body instanceof ArrayBuffer) return { bytes: body.slice(0), type: null };
  if (ArrayBuffer.isView(body)) {
    return { bytes: body.buffer.slice(body.byteOffset, body.byteOffset + body.byteLength), type: null };
  }
  if (body instanceof FormData) {
    const [bytes, type] = native.encodeMultipart([...body]);
    return { bytes, type };
  }
  if (body instanceof URLSearchParams) {
    return { bytes: native.encode(body.toString()), type: "application/x-www-form-urlencoded;charset=UTF-8" };
  }
  return { bytes: native.encode(String(body)), type: "text/plain;charset=UTF-8" };
}

class Body {
  get bodyUsed() { return this[internal].used; }
  arrayBuffer() {
    const state = this[internal];
    if (state.used) return Promise.reject(new TypeError("The body has already been read"));
    if (state.bytes) state.used = true;
    return Promise.resolve(state.bytes || new ArrayBuffer(0));
  }
  bytes() { return this.arrayBuffer().then((b) => new Uint8Array(b)); }
  text() { return this.arrayBuffer().then((b) => native.decode(b, "")); }
  json() { return this.text().then(JSON.parse); }
  formData() {
    return this.text().then((text) => {
      if (!/^application\/x-www-form-urlencoded/i.test(this.headers.get("content-type") || "")) {
        throw new TypeError("formData: the body is not URL-encoded form data");
      }
      const data = new FormData();
      for (const [name, value] of parseQuery(text)) data.append(name, value);
      return data;
    });
  }
}

function copyBody(state) {
  if (state.used) throw new TypeError("The body has already been read");
  return state.bytes && state.bytes.slice(0);
}

const plainMethods = ["DELETE", "GET", "HEAD", "OPTIONS", "POST", "PUT"];

class Request extends Body {
  constructor(input, init) {
    super();
    init = init || {};
    const from = input instanceof Request ? input : null;
    const state = { used: false, bytes: null };
    Object.defineProperty(this, internal, { value: state });

    let method = String(init.method !== undefined ? init.method : from ? from.method : "GET");
    if (plainMethods.includes(method.toUpperCase())) method = method.toUpperCase();
    if (!token.test(method) || /^(connect|trace|track)$/i.test(method)) throw new TypeError(`Invalid method: ${method}`);
    state.method = method;
    state.url = from ? from.url : native.resolve(String(input));
    state.credentials = String(init.credentials || (from ? from.credentials : "same-origin"));
    state.signal = init.signal !== undefined ? init.signal : from ? from.signal : null;
    state.redirect = String(init.redirect || (from ? from.redirect : "follow"));
    this.headers = new Headers(init.headers !== undefined ? init.headers : from ? from.headers : undefined);

    let type = null;
    if (init.body !== undefined && init.body !== null) ({ bytes: state.bytes, type } = extractBody(init.body));
    else if (from) state.bytes = copyBody(from[internal]);
    if (state.bytes && (method === "GET" || method === "HEAD")) throw new TypeError(`A ${method} request cannot have a body`);
    if (type && !this.headers.has("content-type")) this.headers.set("content-type", type);
  }
  get method() { return this[internal].method; }
  get url() { return this[internal].url; }
  get credentials() { return this[internal].credentials; }
  get redirect() { return this[internal].redirect; }
  get signal() { return this[internal].signal; }
  clone() { return new Request(this); }
  get [Symbol.toStringTag]() { return "Request"; }
}

class Response extends Body {
  constructor(body, init) {
    super();
    init = init || {};
    const { bytes, type } = extractBody(body);
    const status = init.status === undefined ? 200 : Number(init.status);
    if (!(status >= 200 && status <= 599)) throw new RangeError(`Invalid status: ${init.status}`);
    Object.defineProperty(this, internal, {
      value: { used: false, bytes, status, statusText: String(init.statusText || ""), url: "", redirected: false, type: "default" },
    });
    this.headers = new Headers(init.headers);
    if (type && !this.headers.has("content-type")) this.headers.set("content-type", type);
  }
  get status() { return this[internal].status; }
  get statusText() { return this[internal].statusText; }
  get ok() { return this.status >= 200 && this.status <= 299; }
  get url() { return this[internal].url; }
  get redirected() { return this[internal].redirected; }
  get type() { return this[internal].type; }
  clone() {
    const state = this[internal];
    const copy = new Response(copyBody(state), { status: state.status, statusText: state.statusText, headers: this.headers });
    const { url, redirected, type } = state;
    Object.assign(copy[internal], { url, redirected, type });
    return copy;
  }
  static json(data, init) {
    const r = new Response(JSON.stringify(data), init);
    if (!init || !new Headers(init.headers).has("content-type")) r.headers.set("content-type", "application/json");
    return r;
  }
  static error() {
    const r = new Response();
    Object.assign(r[internal], { status: 0, type: "error" });
    return r;
  }
  get [Symbol.toStringTag]() { return "Response"; }
}

function sentHeaders(headers) {
  return [...headers].filter(([name]) => !native.isForbiddenHeader(name));
}

function fetch(input, init) {
  return new Promise((resolve, reject) => {
    const req = new Request(input, init);
    const signal = req.signal;
    if (signal && signal.aborted) return reject(signal.reason);

    let settled = false;
    const cancel = native.send(req.method, req.url, sentHeaders(req.headers), copyBody(req[internal]), req.credentials, (err, r) => {
      if (settled) return;
      settled = true;
      if (signal) signal.removeEventListener("abort", onAbort);
      if (err !== null) return reject(new TypeError("Failed to fetch: " + err));
      if (r.redirected && req.redirect === "error") return reject(new TypeError("Failed to fetch: unexpected redirect"));
      const res = new Response(null, { statusText: r.statusText, headers: r.headers });
      const empty = [204, 205, 304].includes(r.status) || req.method === "HEAD";
      Object.assign(res[internal], {
        status: r.status, url: r.url, redirected: r.redirected, type: "basic", bytes: empty ? null : r.body,
      });
      resolve(res);
    });
    function onAbort() {
      if (settled) return;
      settled = true;
      cancel();
      reject(signal.reason);
    }
    if (signal) signal.addEventListener("abort", onAbort, { once: true });
  });
}
