import { describe, expect, test } from "bun:test";
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";

// TON-619: what the built landing pages link to and promise. It needs a build of the present code:
// `cd apps/site && bun run build`. Without one the tests are skipped.

const SITE = path.resolve(import.meta.dir, "../apps/site");
const built = existsSync(path.join(SITE, ".next/BUILD_ID"));
const PAGES = ["index", "features", "features/threads", "features/captains", "features/machines", "terms"];
const read = (page) => readFileSync(path.join(SITE, `.next/server/app/${page}.html`), "utf8");
const DOCS = path.resolve(import.meta.dir, "../apps/docs/content/docs");
const all = (html, pattern) => [...html.matchAll(pattern)].map((m) => m[1].replaceAll("&amp;", "&"));
const card = (html, name) => html.split("<h3").find((part) => part.replace(/^[^>]*>/, "").startsWith(`${name}</h3>`));

describe.skipIf(!built)("the landing pages", () => {
  const html = built ? Object.fromEntries(PAGES.map((page) => [page, read(page)])) : {};

  test("links to the repository, to pages and to docs that exist", () => {
    const ids = Object.fromEntries(PAGES.map((page) => [page === "index" ? "/" : `/${page}`, new Set(all(html[page], /\sid="([^"]+)"/g))]));
    for (const page of PAGES) {
      for (const href of all(html[page], /<a\b[^>]*\shref="([^"]+)"/g)) {
        if (href.startsWith("https://github.com/")) expect(href).toStartWith("https://github.com/universeio/ton618");
        const docs = /\.sh\/docs\/([^#]+)/.exec(href);
        if (docs?.[1]) expect([href, ["", "/index"].some((end) => existsSync(path.join(DOCS, `${docs[1]}${end}.mdx`)))]).toEqual([href, true]);
        if (!/^[/#]/.test(href) || /^\/(signin|privacy|new)/.test(href)) continue;
        const [to, hash] = href.startsWith("#") ? [page === "index" ? "/" : `/${page}`, href.slice(1)] : href.split("#");
        expect([href, Boolean(ids[to]) && (!hash || hash === "main" || ids[to].has(hash))]).toEqual([href, true]);
      }
    }
  });

  test("offers only the free plan, and the contact form of Billing through sign-in", () => {
    for (const paid of ["Lite", "Pro", "Max"]) {
      const text = card(html.index, paid);
      expect([paid, text.includes("Not available yet"), /<a\b|<button/.test(text.split("</dl>")[0])]).toEqual([paid, true, false]);
    }
    expect(card(html.index, "Free")).toContain('href="/signin?return=%2Fnew"');
    expect(card(html.index, "Enterprise")).toContain('href="/signin?return=%2Fsettings%2Fbilling"');
  });

  /** Width and height as the file says them: the `ispe` box of an AVIF. */
  const pixels = (src) => {
    const file = readFileSync(path.join(SITE, src.replace("/_next/", ".next/")));
    const at = file.indexOf("ispe");
    return [file.readUInt32BE(at + 8), file.readUInt32BE(at + 12)];
  };

  test("says the size of every picture before it loads, so nothing moves, and has a text for people who can't see it", () => {
    let windows = 0;
    for (const page of PAGES) {
      for (const tag of html[page].match(/<(?:img|source)\b[^>]*>/g) ?? []) {
        const said = ["width", "height"].map((side) => Number(new RegExp(`\\s${side}="(\\d+)"`).exec(tag)?.[1]));
        expect([tag, said.every((n) => n > 0), tag.startsWith("<source") || /\salt="/.test(tag)]).toEqual([tag, true, true]);
        const src = /\ssrc(?:set)?="([^"]+\.avif)"/i.exec(tag)?.[1];
        if (!src) continue;
        windows += 1;
        expect([src, ...said]).toEqual([src, ...pixels(src)]);
      }
    }
    expect(windows).toBeGreaterThan(20);
  });
});
