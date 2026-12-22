import { afterAll, afterEach, beforeAll } from "bun:test";
import type * as React from "react";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";

/** Just enough of a DOM for React to mount real views: a tree, attributes and text. No events. */
export class FakeNode {
  parentNode: FakeNode | null = null;
  childNodes: FakeNode[] = [];
  attributes = new Map<string, string>();
  nodeValue = "";
  namespaceURI = "http://www.w3.org/1999/xhtml";
  clientWidth = 1024;
  clientHeight = 768;
  scrollTop = 0;
  scrollHeight = 0;
  style = {
    setProperty() {},
    removeProperty() {},
  };

  constructor(
    readonly nodeType: number,
    readonly tagName: string,
    readonly ownerDocument: FakeDocument,
  ) {}

  get nodeName(): string {
    return this.tagName;
  }
  get firstChild(): FakeNode | null {
    return this.childNodes[0] ?? null;
  }
  get nextSibling(): FakeNode | null {
    const siblings = this.parentNode?.childNodes ?? [];
    return siblings[siblings.indexOf(this) + 1] ?? null;
  }
  get textContent(): string {
    return this.nodeType === 3 ? this.nodeValue : this.childNodes.map((c) => c.textContent).join("");
  }
  set textContent(text: string) {
    if (this.nodeType === 3) {
      this.nodeValue = text;
      return;
    }
    for (const child of [...this.childNodes]) this.removeChild(child);
    if (text) this.appendChild(this.ownerDocument.createTextNode(text));
  }
  insertBefore(child: FakeNode, before: FakeNode | null): FakeNode {
    child.parentNode?.removeChild(child);
    const at = before ? this.childNodes.indexOf(before) : this.childNodes.length;
    this.childNodes.splice(at, 0, child);
    child.parentNode = this;
    return child;
  }
  appendChild(child: FakeNode): FakeNode {
    return this.insertBefore(child, null);
  }
  removeChild(child: FakeNode): FakeNode {
    this.childNodes = this.childNodes.filter((c) => c !== child);
    child.parentNode = null;
    return child;
  }
  setAttribute(name: string, value: string): void {
    this.attributes.set(name, String(value));
  }
  getAttribute(name: string): string | null {
    return this.attributes.get(name) ?? null;
  }
  removeAttribute(name: string): void {
    this.attributes.delete(name);
  }
  hasAttribute(name: string): boolean {
    return this.attributes.has(name);
  }
  contains(other: FakeNode | null): boolean {
    for (let node = other; node; node = node.parentNode) if (node === this) return true;
    return false;
  }
  /** Only `[name="value"]`. */
  querySelectorAll(selector: string): FakeNode[] {
    const [, name, value] = selector.match(/^\[([^=\]]+)="([^"]*)"\]$/) ?? [];
    return this.childNodes.flatMap((c) => [
      ...(name && c.getAttribute(name) === value ? [c] : []),
      ...c.querySelectorAll(selector),
    ]);
  }
  querySelector(selector: string): FakeNode | null {
    return this.querySelectorAll(selector)[0] ?? null;
  }
  getBoundingClientRect() {
    return { top: 0, left: 0, right: 1024, bottom: 768, width: 1024, height: 768 };
  }
  getRootNode(): FakeDocument {
    return this.ownerDocument;
  }
  addEventListener(): void {}
  removeEventListener(): void {}
  setSelectionRange(): void {}
  scrollIntoView(): void {}
  scrollTo(): void {}
  focus(): void {}
  blur(): void {}
}

class FakeDocument {
  nodeType = 9;
  activeElement = null;
  defaultView = globalThis;
  documentElement = new FakeNode(1, "HTML", this);
  body = this.documentElement.appendChild(new FakeNode(1, "BODY", this));

  createElement(tag: string): FakeNode {
    return new FakeNode(1, tag.toUpperCase(), this);
  }
  createElementNS(namespace: string, tag: string): FakeNode {
    const node = this.createElement(tag);
    node.namespaceURI = namespace;
    return node;
  }
  createTextNode(text: string): FakeNode {
    const node = new FakeNode(3, "#text", this);
    node.nodeValue = text;
    return node;
  }
  createComment(): FakeNode {
    return new FakeNode(8, "#comment", this);
  }
  querySelector(selector: string): FakeNode | null {
    return this.documentElement.querySelector(selector);
  }
  addEventListener(): void {}
  removeEventListener(): void {}
}

class FakeObserver {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}

/** Installs the fake DOM for a test file and returns `mount`; mounted trees are removed after each test. */
export function useFakeDom(): (element: React.ReactNode) => FakeNode {
  const g = globalThis as Record<string, unknown>;
  const saved = new Map<string, unknown>();
  let roots: Root[] = [];
  let doc: FakeDocument;
  beforeAll(() => {
    doc = new FakeDocument();
    const fakes: Record<string, unknown> = {
      window: globalThis,
      document: doc,
      Element: FakeNode,
      HTMLElement: FakeNode,
      SVGElement: FakeNode,
      Node: FakeNode,
      HTMLIFrameElement: class {},
      CSS: { escape: (s: string) => s },
      ResizeObserver: FakeObserver,
      IntersectionObserver: FakeObserver,
      MutationObserver: FakeObserver,
      getComputedStyle: () => ({ getPropertyValue: () => "" }),
      requestAnimationFrame: (cb: (t: number) => void) => setTimeout(() => cb(Date.now()), 16),
      cancelAnimationFrame: (id: ReturnType<typeof setTimeout>) => clearTimeout(id),
      addEventListener: () => {},
      removeEventListener: () => {},
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
      innerWidth: 1280,
      history: { length: 1 },
      location: { href: "http://127.0.0.1/", pathname: "/", search: "", hash: "" },
    };
    for (const [key, value] of Object.entries(fakes)) {
      saved.set(key, g[key]);
      g[key] = value;
    }
  });
  afterEach(() => {
    for (const root of roots) flushSync(() => root.unmount());
    roots = [];
  });
  afterAll(async () => {
    // React flushes passive effects on a later task; let it finish first.
    await new Promise((resolve) => setTimeout(resolve, 50));
    for (const [key, value] of saved) {
      if (value === undefined) delete g[key];
      else g[key] = value;
    }
  });
  return (element) => {
    const container = doc.body.appendChild(doc.createElement("div"));
    const root = createRoot(container as unknown as HTMLElement);
    roots.push(root);
    flushSync(() => root.render(element));
    return container;
  };
}
