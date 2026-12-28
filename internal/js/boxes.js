// Stand-ins for the members that automation tools use to find out where to
// click. uzura has no layout: every visible element gets a box of its own, and
// a point leads back to the element whose box it is in.
(function (native) {
  "use strict";
  class Node {
    contains(other) { return !!other && native.contains(this, other); }
    getRootNode() { return native.root(this); }
    get isConnected() { return native.root(this) === document; }
    get ownerDocument() { return document; }
  }
  Object.assign(Node, {
    ELEMENT_NODE: 1, TEXT_NODE: 3, COMMENT_NODE: 8, DOCUMENT_NODE: 9, DOCUMENT_FRAGMENT_NODE: 11,
  });
  class Document extends Node {
    elementFromPoint(x, y) { return native.elementFromPoint(x, y); }
  }
  class ShadowRoot extends Node {}
  class NodeList {
    *[Symbol.iterator]() { for (let i = 0; i < this.length; i++) yield this[i]; }
  }
  class Element extends Node {
    get localName() { return native.localName(this); }
    get assignedSlot() { return null; }
    get clientWidth() { return size(this, "width"); }
    get clientHeight() { return size(this, "height"); }
    getBoundingClientRect() { return rect(native.box(this) || [0, 0, 0, 0]); }
    getClientRects() {
      const box = native.box(this);
      return box ? [rect(box)] : [];
    }
    scrollIntoView() {}
    scrollIntoViewIfNeeded() {}
  }
  class HTMLElement extends Element {}
  class HTMLLabelElement extends HTMLElement {
    get control() { return native.control(this); }
  }
  class SVGElement extends Element {
    get ownerSVGElement() {
      const parent = this.parentNode;
      return parent && parent.closest ? parent.closest("svg") : null;
    }
  }

  function rect([x, y, width, height]) {
    return { x, y, width, height, left: x, top: y, right: x + width, bottom: y + height };
  }
  function size(el, name) {
    if (el === document.documentElement) return native.viewport[name === "width" ? 0 : 1];
    return el.getBoundingClientRect()[name];
  }

  class IntersectionObserver {
    #callback;
    #targets = new Set();
    #queued = false;
    constructor(callback) { this.#callback = callback; }
    observe(target) {
      this.#targets.add(target);
      if (this.#queued) return;
      this.#queued = true;
      Promise.resolve().then(() => {
        this.#queued = false;
        const entries = Array.from(this.#targets, (target) => {
          const shown = target.getClientRects().length > 0;
          const box = target.getBoundingClientRect();
          return {
            target, isIntersecting: shown, intersectionRatio: shown ? 1 : 0,
            boundingClientRect: box, intersectionRect: box, rootBounds: null, time: 0,
          };
        });
        if (entries.length > 0) this.#callback(entries, this);
      });
    }
    unobserve(target) { this.#targets.delete(target); }
    disconnect() { this.#targets.clear(); }
    takeRecords() { return []; }
  }

  const classes = {
    Node, Document, ShadowRoot, NodeList, Element, HTMLElement, HTMLLabelElement,
    SVGElement, IntersectionObserver,
  };
  for (const name of Object.keys(classes)) {
    Object.defineProperty(globalThis, name, { value: classes[name], writable: true, configurable: true });
  }
  Object.setPrototypeOf(document, Document.prototype);
  return {
    element: HTMLElement.prototype, label: HTMLLabelElement.prototype,
    svg: SVGElement.prototype, list: NodeList.prototype,
  };
})
