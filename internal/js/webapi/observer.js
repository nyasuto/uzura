// IntersectionObserver.

// Nothing is laid out, so everything that could be shown counts as visible.
class IntersectionObserver {
  constructor(callback) { Object.defineProperty(this, internal, { value: { callback, targets: new Set() } }); }
  observe(target) {
    const { callback, targets } = this[internal];
    if (targets.has(target)) return;
    targets.add(target);
    native.post(() => {
      if (!targets.has(target)) return;
      const rect = target.getBoundingClientRect();
      const visible = target.getClientRects().length > 0;
      callback([{
        target, isIntersecting: visible, intersectionRatio: visible ? 1 : 0, time: Date.now(),
        boundingClientRect: rect, intersectionRect: rect, rootBounds: null,
      }], this);
    });
  }
  unobserve(target) { this[internal].targets.delete(target); }
  disconnect() { this[internal].targets.clear(); }
  takeRecords() { return []; }
}
