// Headers.

const token = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/;

function headerName(name) {
  name = String(name);
  if (!token.test(name)) throw new TypeError(`Invalid header name: "${name}"`);
  return name.toLowerCase();
}

function headerValue(value) {
  value = String(value).replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, "");
  if (/[\0\r\n]/.test(value)) throw new TypeError("Invalid header value");
  return value;
}

class Headers {
  constructor(init) {
    Object.defineProperty(this, internal, { value: new Map() });
    if (init === undefined || init === null) return;
    if (typeof init !== "object") throw new TypeError("Headers: the argument is not an object");
    const pairs = typeof init[Symbol.iterator] === "function" ? init : Object.entries(init);
    for (const [name, value] of pairs) this.append(name, value);
  }
  append(name, value) {
    name = headerName(name);
    value = headerValue(value);
    const map = this[internal];
    map.set(name, map.has(name) ? map.get(name) + ", " + value : value);
  }
  set(name, value) { this[internal].set(headerName(name), headerValue(value)); }
  get(name) {
    const value = this[internal].get(headerName(name));
    return value === undefined ? null : value;
  }
  has(name) { return this[internal].has(headerName(name)); }
  delete(name) { this[internal].delete(headerName(name)); }
  getSetCookie() { return []; }
  forEach(fn, self) { for (const [name, value] of this) fn.call(self, value, name, this); }
  entries() { return [...this[internal]].sort((a, b) => (a[0] < b[0] ? -1 : 1))[Symbol.iterator](); }
  keys() { return [...this].map((e) => e[0])[Symbol.iterator](); }
  values() { return [...this].map((e) => e[1])[Symbol.iterator](); }
  [Symbol.iterator]() { return this.entries(); }
  get [Symbol.toStringTag]() { return "Headers"; }
}
