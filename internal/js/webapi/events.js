// Events for objects outside the document, and AbortController.

const internal = Symbol("internal");

class DOMException extends Error {
  constructor(message = "", name = "Error") {
    super(message);
    Object.defineProperty(this, "name", { value: name, configurable: true });
    const code = { AbortError: 20, TimeoutError: 23, SyntaxError: 12, InvalidStateError: 11, NetworkError: 19 }[name];
    Object.defineProperty(this, "code", { value: code || 0, configurable: true });
  }
}

// ---- Events for objects that are not part of the document ----

class Emitter {
  constructor() {
    Object.defineProperty(this, internal, { value: { listeners: [] } });
  }
  addEventListener(type, fn, options) {
    if (!fn) return;
    const list = this[internal].listeners;
    if (list.some((l) => l.type === type && l.fn === fn)) return;
    list.push({ type, fn, once: !!(options && options.once) });
  }
  removeEventListener(type, fn) {
    const state = this[internal];
    state.listeners = state.listeners.filter((l) => l.type !== type || l.fn !== fn);
  }
  dispatchEvent(event) {
    emit(this, event.type, event);
    return !event.defaultPrevented;
  }
}

function emit(target, type, fields) {
  const event = Object.assign({ bubbles: false, cancelable: false, defaultPrevented: false }, fields, {
    type, target, currentTarget: target,
    preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {},
  });
  const run = (fn) => {
    try {
      if (typeof fn === "function") fn.call(target, event);
      else fn.handleEvent(event);
    } catch (err) {
      native.reportError(String((err && err.stack) || err));
    }
  };
  if (typeof target["on" + type] === "function") run(target["on" + type]);
  for (const l of target[internal].listeners.slice()) {
    if (l.type !== type) continue;
    if (l.once) target.removeEventListener(type, l.fn);
    run(l.fn);
  }
}

// ---- AbortController ----

const signalKey = Symbol("signal");

class AbortSignal extends Emitter {
  constructor(key) {
    if (key !== signalKey) throw new TypeError("Illegal constructor");
    super();
    this.onabort = null;
    this[internal].aborted = false;
  }
  get aborted() { return this[internal].aborted; }
  get reason() { return this[internal].reason; }
  throwIfAborted() { if (this.aborted) throw this.reason; }
  static abort(reason) {
    const c = new AbortController();
    c.abort(reason);
    return c.signal;
  }
  static timeout(ms) {
    const c = new AbortController();
    setTimeout(() => c.abort(new DOMException("The operation timed out.", "TimeoutError")), ms);
    return c.signal;
  }
  static any(signals) {
    const c = new AbortController();
    for (const s of signals) {
      if (s.aborted) { c.abort(s.reason); break; }
      s.addEventListener("abort", () => c.abort(s.reason), { once: true });
    }
    return c.signal;
  }
}

class AbortController {
  constructor() {
    Object.defineProperty(this, "signal", { value: new AbortSignal(signalKey), enumerable: true });
  }
  abort(reason) {
    const state = this.signal[internal];
    if (state.aborted) return;
    state.aborted = true;
    state.reason = reason === undefined ? new DOMException("The operation was aborted.", "AbortError") : reason;
    emit(this.signal, "abort");
  }
}
