/**
 * Browser commands executed on one tab over the Chrome DevTools Protocol
 * (`webContents.debugger`): snapshot, click, fill, type, press, scroll, read, eval, wait,
 * screenshot. Navigation and tab lifecycle live in BrowserManager.
 */
import { nativeImage, type WebContents } from "electron";
import { keyEventsForChord, parseKeyChord } from "./keys";
import { buildSnapshot, normalizeRef, type AXNode, type SnapshotRef } from "./snapshot";
import { BrowserCommandError, type ConsoleEntry } from "./types";

export const CDP_TIMEOUT_MS = 15_000;
const DEFAULT_READ_CHARS = 20_000;
const MAX_READ_CHARS = 200_000;
const DEFAULT_WAIT_MS = 10_000;
const MAX_WAIT_MS = 120_000;

export function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export function withTimeout<T>(promise: Promise<T>, ms: number, what: string): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return Promise.race([
    promise,
    new Promise<T>((_, reject) => {
      timer = setTimeout(() => reject(new BrowserCommandError("browser_error", `${what} timed out after ${ms} ms`)), ms);
    }),
  ]).finally(() => clearTimeout(timer));
}

/** What a command needs from its tab (implemented by BrowserManager's tab handle). */
export interface CdpTab {
  readonly id: string;
  readonly webContents: WebContents;
  refs: Map<string, SnapshotRef>;
  console: ConsoleEntry[];
  /** CSS viewport size of the tab's view. */
  viewportSize(): { width: number; height: number };
  /** Send one CDP command (attaches the debugger on demand). */
  send<T = unknown>(method: string, params?: Record<string, unknown>, timeoutMs?: number): Promise<T>;
  /** Resolve after the current navigation settles (or `timeoutMs`). */
  waitForLoad(timeoutMs: number): Promise<{ timedOut: boolean; error?: string }>;
  /** Number of main-frame cross-document navigations started so far. */
  navigationCount(): number;
  /** True while the view sits in the hidden parking window (no one is looking at it). */
  isParked(): boolean;
}

type Args = Record<string, unknown>;

function str(args: Args, key: string): string | undefined {
  const v = args[key];
  if (v === undefined || v === null) return undefined;
  return typeof v === "string" ? v : String(v);
}

function num(args: Args, key: string): number | undefined {
  const v = args[key];
  if (v === undefined || v === null || v === "") return undefined;
  const n = typeof v === "number" ? v : Number(v);
  return Number.isFinite(n) ? n : undefined;
}

function requireRef(tab: CdpTab, args: Args): { ref: string; target: SnapshotRef } {
  const ref = normalizeRef(args.ref);
  if (!ref) {
    throw new BrowserCommandError("invalid_args", "a ref like e3 is required (run `galaxia browser snapshot` to get refs)");
  }
  const target = tab.refs.get(ref);
  if (!target) {
    throw new BrowserCommandError(
      "ref_not_found",
      tab.refs.size === 0
        ? `unknown ref ${ref}: take a snapshot first (\`galaxia browser snapshot\`)`
        : `unknown ref ${ref}: the last snapshot has e1..e${tab.refs.size}; refs reset on every snapshot`,
    );
  }
  return { ref, target };
}

function staleRef(ref: string, err: unknown): BrowserCommandError {
  const message = err instanceof Error ? err.message : String(err);
  if (/no node|could not find node|node with given id|does not belong to the document/i.test(message)) {
    return new BrowserCommandError("ref_not_found", `ref ${ref} is stale (the page changed); run \`galaxia browser snapshot\` again`);
  }
  return new BrowserCommandError("browser_error", `${ref}: ${message}`);
}

function pageInfo(tab: CdpTab): { tabId: string; url: string; title: string } {
  const wc = tab.webContents;
  return { tabId: tab.id, url: wc.getURL(), title: wc.getTitle() };
}

// --- snapshot ---

export async function snapshot(tab: CdpTab, args: Args) {
  await tab.send("Accessibility.enable");
  const { nodes } = await tab.send<{ nodes: AXNode[] }>("Accessibility.getFullAXTree", {}, 30_000);
  const result = buildSnapshot(nodes, { maxLines: num(args, "maxLines") });
  tab.refs = result.refs;
  return {
    ...pageInfo(tab),
    snapshot: result.text,
    refCount: result.refs.size,
    ...(result.truncatedLines > 0 ? { truncatedLines: result.truncatedLines } : {}),
  };
}

// --- pointer ---

/**
 * A view in the hidden parking window gets no compositor frames, and without a frame
 * Chromium's hit testing drops mouse events (keyboard input is unaffected). Each new
 * document starts frameless. A tiny CDP screenshot forces one frame, after which pointer
 * input lands. Shown tabs paint on their own and skip this.
 */
async function ensureFrame(tab: CdpTab): Promise<void> {
  if (!tab.isParked()) return;
  try {
    await tab.send("Page.captureScreenshot", {
      format: "png",
      clip: { x: 0, y: 0, width: 1, height: 1, scale: 1 },
    });
  } catch {
    // Best effort: the input may still land.
  }
}

type Quad = number[];

function quadCenter(q: Quad): { x: number; y: number } {
  return { x: (q[0]! + q[2]! + q[4]! + q[6]!) / 4, y: (q[1]! + q[3]! + q[5]! + q[7]!) / 4 };
}

function quadArea(q: Quad): number {
  const w = Math.abs(q[2]! - q[0]!);
  const h = Math.abs(q[5]! - q[1]!);
  return w * h;
}

async function elementCenter(tab: CdpTab, ref: string, backendNodeId: number): Promise<{ x: number; y: number } | null> {
  try {
    await tab.send("DOM.scrollIntoViewIfNeeded", { backendNodeId });
  } catch (err) {
    const e = staleRef(ref, err);
    if (e.code === "ref_not_found") throw e;
  }
  let model: { content: Quad; border: Quad } | undefined;
  try {
    ({ model } = await tab.send<{ model: { content: Quad; border: Quad } }>("DOM.getBoxModel", { backendNodeId }));
  } catch (err) {
    const e = staleRef(ref, err);
    if (e.code === "ref_not_found") throw e;
    return null; // no layout box (display: contents, hidden): fall back to a JS click
  }
  await ensureFrame(tab);
  const quad = quadArea(model.content) > 0 ? model.content : model.border;
  if (quadArea(quad) <= 0) return null;
  const center = quadCenter(quad);
  const { width, height } = tab.viewportSize();
  if (center.x < 0 || center.y < 0 || center.x > width || center.y > height) return null;
  return center;
}

async function callOnNode<T = unknown>(tab: CdpTab, ref: string, backendNodeId: number, fn: string, args: unknown[] = []): Promise<T> {
  let objectId: string | undefined;
  try {
    ({ object: { objectId } } = (await tab.send<{ object: { objectId?: string } }>("DOM.resolveNode", { backendNodeId })) as {
      object: { objectId?: string };
    });
  } catch (err) {
    throw staleRef(ref, err);
  }
  if (!objectId) throw new BrowserCommandError("ref_not_found", `ref ${ref} no longer resolves; run snapshot again`);
  try {
    const res = await tab.send<{ result: { value?: T }; exceptionDetails?: { text?: string; exception?: { description?: string } } }>(
      "Runtime.callFunctionOn",
      { objectId, functionDeclaration: fn, arguments: args.map((value) => ({ value })), returnByValue: true, awaitPromise: true },
    );
    if (res.exceptionDetails) {
      throw new BrowserCommandError("eval_error", res.exceptionDetails.exception?.description ?? res.exceptionDetails.text ?? "script error");
    }
    return res.result.value as T;
  } finally {
    void tab.send("Runtime.releaseObject", { objectId }).catch(() => undefined);
  }
}

async function mouseClick(tab: CdpTab, x: number, y: number, clickCount = 1): Promise<void> {
  await tab.send("Input.dispatchMouseEvent", { type: "mouseMoved", x, y, button: "none" });
  for (let i = 1; i <= clickCount; i += 1) {
    await tab.send("Input.dispatchMouseEvent", { type: "mousePressed", x, y, button: "left", buttons: 1, clickCount: i });
    await tab.send("Input.dispatchMouseEvent", { type: "mouseReleased", x, y, button: "left", buttons: 0, clickCount: i });
  }
}

/** After an input that may navigate, wait for that navigation to settle. */
async function settleAfterInput(tab: CdpTab, navBefore: number, urlBefore: string): Promise<boolean> {
  await delay(150);
  if (tab.navigationCount() !== navBefore || tab.webContents.isLoading()) {
    await tab.waitForLoad(10_000);
  }
  return tab.webContents.getURL() !== urlBefore || tab.navigationCount() !== navBefore;
}

export async function click(tab: CdpTab, args: Args) {
  const { ref, target } = requireRef(tab, args);
  const navBefore = tab.navigationCount();
  const urlBefore = tab.webContents.getURL();
  const point = await elementCenter(tab, ref, target.backendNodeId);
  const count = args.double === true ? 2 : 1;
  if (point) {
    await mouseClick(tab, point.x, point.y, count);
  } else {
    await callOnNode(tab, ref, target.backendNodeId, "function(){ this.click(); }");
  }
  const navigated = await settleAfterInput(tab, navBefore, urlBefore);
  return { ...pageInfo(tab), ref, role: target.role, name: target.name, navigated };
}

const FOCUS_AND_SELECT = `function () {
  this.focus();
  if (typeof this.select === "function" && this.tagName !== "SELECT") { this.select(); return this.tagName; }
  if (this.isContentEditable) {
    const range = document.createRange();
    range.selectNodeContents(this);
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
  }
  return this.tagName;
}`;

const SET_SELECT_VALUE = `function (wanted) {
  const opts = Array.from(this.options);
  const hit = opts.find((o) => o.value === wanted) || opts.find((o) => o.label.trim() === wanted.trim()) ||
    opts.find((o) => o.label.trim().toLowerCase() === wanted.trim().toLowerCase());
  if (!hit) return { ok: false, options: opts.map((o) => o.label.trim()).slice(0, 50) };
  this.value = hit.value;
  this.dispatchEvent(new Event("input", { bubbles: true }));
  this.dispatchEvent(new Event("change", { bubbles: true }));
  return { ok: true, value: hit.value, label: hit.label.trim() };
}`;

export async function fill(tab: CdpTab, args: Args) {
  const { ref, target } = requireRef(tab, args);
  const text = str(args, "text") ?? "";
  try {
    await tab.send("DOM.scrollIntoViewIfNeeded", { backendNodeId: target.backendNodeId });
  } catch {
    // Not scrollable into view is fine for focus-based input.
  }
  const tag = await callOnNode<string>(tab, ref, target.backendNodeId, FOCUS_AND_SELECT);
  if (tag === "SELECT") {
    const res = await callOnNode<{ ok: boolean; value?: string; label?: string; options?: string[] }>(
      tab, ref, target.backendNodeId, SET_SELECT_VALUE, [text],
    );
    if (!res.ok) {
      throw new BrowserCommandError("invalid_args", `no option "${text}" in ${ref}; options: ${(res.options ?? []).join(", ")}`);
    }
    return { ...pageInfo(tab), ref, value: res.value, label: res.label };
  }
  if (text) {
    await tab.send("Input.insertText", { text });
  } else {
    // Clear the selection.
    for (const type of ["rawKeyDown", "keyUp"] as const) {
      await tab.send("Input.dispatchKeyEvent", { type, key: "Delete", code: "Delete", windowsVirtualKeyCode: 46, nativeVirtualKeyCode: 46 });
    }
  }
  return { ...pageInfo(tab), ref, role: target.role, name: target.name, filled: text.length };
}

export async function typeText(tab: CdpTab, args: Args) {
  const text = str(args, "text") ?? "";
  if (!text) throw new BrowserCommandError("invalid_args", "type: text is required");
  if (args.ref !== undefined) {
    const { ref, target } = requireRef(tab, args);
    await callOnNode(tab, ref, target.backendNodeId, "function(){ this.focus(); }");
  }
  await tab.send("Input.insertText", { text });
  return { ...pageInfo(tab), typed: text.length };
}

export async function press(tab: CdpTab, args: Args) {
  const key = str(args, "key") ?? "";
  let chord;
  try {
    chord = parseKeyChord(key);
  } catch (err) {
    throw new BrowserCommandError("invalid_args", err instanceof Error ? err.message : String(err));
  }
  const navBefore = tab.navigationCount();
  const urlBefore = tab.webContents.getURL();
  for (const ev of keyEventsForChord(chord)) {
    await tab.send("Input.dispatchKeyEvent", ev as unknown as Record<string, unknown>);
  }
  const navigated = await settleAfterInput(tab, navBefore, urlBefore);
  return { ...pageInfo(tab), key: key.trim(), navigated };
}

export async function scroll(tab: CdpTab, args: Args) {
  const direction = (str(args, "direction") ?? "down").toLowerCase();
  if (!["up", "down", "left", "right"].includes(direction)) {
    throw new BrowserCommandError("invalid_args", "scroll: direction must be up, down, left or right");
  }
  const { width, height } = tab.viewportSize();
  const amount = Math.max(1, Math.round(num(args, "amount") ?? (direction === "up" || direction === "down" ? height * 0.8 : width * 0.8)));
  const deltaX = direction === "left" ? -amount : direction === "right" ? amount : 0;
  const deltaY = direction === "up" ? -amount : direction === "down" ? amount : 0;
  await ensureFrame(tab);
  await tab.send("Input.dispatchMouseEvent", {
    type: "mouseWheel",
    x: Math.round(width / 2),
    y: Math.round(height / 2),
    deltaX,
    deltaY,
  });
  await delay(200);
  const pos = await evaluateValue<{ x: number; y: number; h: number; vh: number }>(
    tab,
    "({ x: Math.round(scrollX), y: Math.round(scrollY), h: document.documentElement.scrollHeight, vh: innerHeight })",
  );
  return { tabId: tab.id, scrollX: pos.x, scrollY: pos.y, scrollHeight: pos.h, viewportHeight: pos.vh };
}

// --- evaluate / read ---

type EvalResponse = {
  result: { type: string; subtype?: string; value?: unknown; description?: string; unserializableValue?: string };
  exceptionDetails?: { text?: string; exception?: { description?: string } };
};

async function evaluateValue<T>(tab: CdpTab, expression: string, timeoutMs = CDP_TIMEOUT_MS): Promise<T> {
  const res = await tab.send<EvalResponse>("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true }, timeoutMs);
  if (res.exceptionDetails) {
    throw new BrowserCommandError("eval_error", res.exceptionDetails.exception?.description ?? res.exceptionDetails.text ?? "script error");
  }
  return res.result.value as T;
}

export async function evaluate(tab: CdpTab, args: Args) {
  const expression = str(args, "expression") ?? str(args, "js") ?? "";
  if (!expression.trim()) throw new BrowserCommandError("invalid_args", "eval: a JavaScript expression is required");
  const timeoutMs = Math.min(Math.max(num(args, "timeoutMs") ?? 20_000, 100), MAX_WAIT_MS);
  const res = await tab.send<EvalResponse>(
    "Runtime.evaluate",
    { expression, returnByValue: true, awaitPromise: true, userGesture: true, replMode: true, timeout: timeoutMs },
    timeoutMs + 2_000,
  );
  if (res.exceptionDetails) {
    throw new BrowserCommandError("eval_error", res.exceptionDetails.exception?.description ?? res.exceptionDetails.text ?? "script error");
  }
  const r = res.result;
  const value = r.unserializableValue !== undefined ? r.unserializableValue : r.value;
  return {
    tabId: tab.id,
    type: r.subtype ? `${r.type}:${r.subtype}` : r.type,
    ...(value !== undefined ? { value } : r.description && r.type !== "undefined" ? { value: r.description } : {}),
  };
}

const READ_PAGE = `(() => {
  const body = document.body;
  return { title: document.title, url: location.href, text: body ? body.innerText : "" };
})()`;

/** Collapse runs of blank lines and trailing spaces in innerText. */
export function tidyPageText(text: string): string {
  return text
    .replace(/\r\n?/g, "\n")
    .replace(/[ \t ]+\n/g, "\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

export async function read(tab: CdpTab, args: Args) {
  const max = Math.min(Math.max(num(args, "maxChars") ?? DEFAULT_READ_CHARS, 200), MAX_READ_CHARS);
  const page = await evaluateValue<{ title: string; url: string; text: string }>(tab, READ_PAGE);
  const full = tidyPageText(page.text ?? "");
  const truncated = full.length > max;
  return {
    tabId: tab.id,
    url: page.url,
    title: page.title,
    text: truncated ? `${full.slice(0, max).trimEnd()}\n…` : full,
    length: full.length,
    truncated,
  };
}

// --- wait ---

export async function wait(tab: CdpTab, args: Args) {
  const timeoutMs = Math.min(Math.max(num(args, "timeoutMs") ?? DEFAULT_WAIT_MS, 0), MAX_WAIT_MS);
  const selector = str(args, "selector");
  const text = str(args, "text");
  const urlPart = str(args, "url");
  const ms = num(args, "ms");
  const started = Date.now();

  if (ms !== undefined && !selector && !text && !urlPart) {
    await delay(Math.min(ms, MAX_WAIT_MS));
    return { tabId: tab.id, matched: `${ms} ms`, elapsedMs: Date.now() - started };
  }

  const checks: { label: string; test: () => Promise<boolean> }[] = [];
  if (selector) {
    checks.push({
      label: `selector ${selector}`,
      test: () =>
        evaluateValue<boolean>(
          tab,
          `(() => { const el = document.querySelector(${JSON.stringify(selector)}); return !!el && el.getClientRects().length > 0; })()`,
        ).catch((err) => {
          if (err instanceof BrowserCommandError && err.code === "eval_error") {
            throw new BrowserCommandError("invalid_args", `invalid selector ${selector}: ${err.message}`);
          }
          return false;
        }),
    });
  }
  if (text) {
    checks.push({
      label: `text "${text}"`,
      test: () =>
        evaluateValue<boolean>(tab, `!!document.body && document.body.innerText.includes(${JSON.stringify(text)})`).catch(() => false),
    });
  }
  if (urlPart) {
    checks.push({ label: `url ~ ${urlPart}`, test: async () => tab.webContents.getURL().includes(urlPart) });
  }
  if (checks.length === 0) {
    checks.push({
      label: "load",
      test: async () =>
        !tab.webContents.isLoading() &&
        (await evaluateValue<string>(tab, "document.readyState").catch(() => "loading")) === "complete",
    });
  }

  for (;;) {
    let all = true;
    for (const check of checks) {
      if (!(await check.test())) {
        all = false;
        break;
      }
    }
    if (all) {
      return { tabId: tab.id, matched: checks.map((c) => c.label).join(" + "), elapsedMs: Date.now() - started };
    }
    if (Date.now() - started >= timeoutMs) {
      throw new BrowserCommandError("wait_timeout", `timed out after ${timeoutMs} ms waiting for ${checks.map((c) => c.label).join(" + ")}`);
    }
    await delay(200);
  }
}

// --- console ---

export function consoleEntries(tab: CdpTab, args: Args) {
  const limit = Math.min(Math.max(num(args, "limit") ?? 50, 1), 500);
  const level = str(args, "level");
  let entries = tab.console;
  if (level) entries = entries.filter((e) => e.level === level || (level === "warn" && e.level === "warning"));
  const out = entries.slice(-limit);
  if (args.clear === true) tab.console = [];
  return { tabId: tab.id, entries: out };
}

// --- screenshot ---

type PngShot = { data: string; width: number; height: number };

function toCssSizedPng(image: Electron.NativeImage, cssWidth: number): PngShot {
  let img = image;
  const size = img.getSize();
  if (cssWidth > 0 && size.width > cssWidth * 1.05) {
    img = img.resize({ width: Math.round(cssWidth), quality: "best" });
  }
  const out = img.getSize();
  return { data: img.toPNG().toString("base64"), width: out.width, height: out.height };
}

export async function screenshot(tab: CdpTab, args: Args) {
  const { width: cssWidth } = tab.viewportSize();
  const fullPage = args.fullPage === true;
  let shot: PngShot | null = null;
  const errors: string[] = [];

  if (!fullPage) {
    // capturePage works while the view is parked in the hidden host window (stayHidden keeps
    // it from being shown); a just-created hidden window may not have a surface yet, so
    // CDP is the fallback.
    try {
      const img = await withTimeout(tab.webContents.capturePage(undefined, { stayHidden: true }), 8_000, "capturePage");
      if (!img.isEmpty()) shot = toCssSizedPng(img, cssWidth);
      else errors.push("capturePage returned an empty image");
    } catch (err) {
      errors.push(err instanceof Error ? err.message : String(err));
    }
  }

  if (!shot) {
    try {
      const params: Record<string, unknown> = { format: "png" };
      if (fullPage) {
        const metrics = await tab.send<{ cssContentSize: { width: number; height: number } }>("Page.getLayoutMetrics");
        const w = Math.ceil(metrics.cssContentSize.width);
        const h = Math.min(Math.ceil(metrics.cssContentSize.height), 16_000);
        params.captureBeyondViewport = true;
        params.clip = { x: 0, y: 0, width: w, height: h, scale: 1 };
      }
      const res = await tab.send<{ data: string }>("Page.captureScreenshot", params, 20_000);
      const img = nativeImage.createFromBuffer(Buffer.from(res.data, "base64"));
      shot = fullPage ? { data: res.data, ...img.getSize() } : toCssSizedPng(img, cssWidth);
    } catch (err) {
      errors.push(err instanceof Error ? err.message : String(err));
    }
  }

  if (!shot) throw new BrowserCommandError("browser_error", `screenshot failed: ${errors.join("; ")}`);
  return { ...pageInfo(tab), format: "png" as const, ...shot };
}
