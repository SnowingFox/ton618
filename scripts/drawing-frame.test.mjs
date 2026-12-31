import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import path from "node:path";
import { chromium } from "playwright";
import { appStylesheet } from "./app-stylesheet.mjs";
import { hasChromium } from "./chat-motion-browser.mjs";

// TON-642: a drawing keeps to its own frame. Real blocks, real CSS, real Chromium: two buttons of the page beside each drawing
// stay as they are, visible and clickable.

const UI = "packages/ui";
let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  const out = await Bun.build({
    entrypoints: [path.resolve(import.meta.dir, "..", UI, "__tests__/drawing-frame.fixture.tsx")],
    target: "browser",
    format: "esm",
    define: { "process.env.NODE_ENV": '"production"' },
  });
  if (!out.success) throw new AggregateError(out.logs);
  script = await out.outputs.find((file) => file.path.endsWith(".js")).text();
  css = await appStylesheet([
    ...["SvgBlock", "DiagramBlock", "DrawingFrame", "ZoomPanLightbox"].map((name) => `${UI}/markdown/${name}.tsx`),
    `${UI}/components/ui/dialog.tsx`,
    `${UI}/__tests__/drawing-frame.fixture.tsx`,
  ]);
  browser = await chromium.launch();
}, 180_000); // the build has Mermaid in it
afterAll(async () => {
  await browser?.close();
});

async function open({ slow = "" } = {}) {
  const page = await browser.newPage({ viewport: { width: 900, height: 900 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(8000);
  const asked = [];
  await page.route("**/*", (route) => {
    const { pathname, host } = new URL(route.request().url());
    if (host !== "fixture.invalid") {
      asked.push(route.request().url());
      if (host === slow) return; // it never answers
      return route.abort();
    }
    if (pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    return route.fulfill({
      contentType: "text/html",
      body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script>`,
    });
  });
  await page.goto("https://fixture.invalid/");
  await page.waitForFunction(() => Boolean(window.show));
  return { page, asked };
}

/** Everything that a person sees of a button of the page. */
const look = (page) =>
  page.evaluate(() =>
    ["before", "after"].map((id) => {
      const button = document.getElementById(id);
      button.scrollIntoView({ block: "center" }); // a tall drawing pushes it down
      const box = button.getBoundingClientRect();
      const style = getComputedStyle(button);
      return {
        size: [box.width, box.height].map(Math.round),
        style: ["display", "visibility", "opacity", "color", "backgroundColor", "position", "transform", "fontSize", "pointerEvents"].map((name) => style[name]).join("|"),
        onTop: document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2) === button,
      };
    }),
  );

/** Shows one drawing between the buttons and checks them against the page without it. */
async function keepsToItself(page, kind, source, name) {
  await page.evaluate(() => window.show([]));
  const alone = await look(page);
  const clicks = await page.evaluate(() => window.clicks);
  await page.evaluate((shown) => window.show([shown]), { kind, source });
  const shown = page.locator('[data-slot="drawing-frame"] svg, [data-state="error"]').first();
  await shown.waitFor({ state: "attached" });
  await page.waitForTimeout(50);
  expect([name, await look(page)]).toEqual([name, alone]);
  await page.click("#before");
  await page.click("#after");
  expect([name, await page.evaluate(() => window.clicks)]).toEqual([name, clicks + 2]);
}

const COVER = '<rect width="9999" height="9999" fill="red"/>';
const svg = (inner, attrs = "") => `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 40" ${attrs}>${inner}</svg>`;
const sheet = (rules) => svg(`<style><![CDATA[${rules}]]></style>${COVER}`);
const PLACED = "position:fixed;inset:0;z-index:2147483647;width:100vw;height:100vh";

const DRAWINGS = {
  "placed by its style": svg(COVER, `style="${PLACED}"`),
  "placed in capitals and escapes": svg(COVER, `style="P\\6fSITION/**/:FIXED;top:0;left:0;width:100vw;height:100vh"`),
  "a part that is placed": svg(`<g style="${PLACED}">${COVER}</g>`),
  "placed by a rule": sheet(`svg { ${PLACED} }`),
  "moved and grown": svg(COVER, 'style="transform:scale(99);translate:0 -200px;overflow:visible" transform="scale(99)" overflow="visible"'),
  "moved by an animation": sheet("@keyframes go { from, to { transform: scale(99) } } svg { animation: go 1s infinite } *, :root { animation: go 1s infinite }"),
  "a rule for button": sheet("button { display: none; opacity: 0; fill: red; color: red }"),
  "rules for the page": sheet(":root, html, body, *, body *, html button, :is(button), :not(svg), #before, .node, .hot { opacity: 0; display: none; pointer-events: none; font-size: 1px }"),
  "rules in rules": sheet("@media all { button { opacity: 0 } @supports (fill: red) { * { opacity: 0 } } } svg { html & , button, body:has(&) button { opacity: 0 } }"),
  "rules behind a stray bracket": sheet("rect { fill: red } } button { opacity: 0 } a:is( { fill: red } button { opacity: 0 }"),
  "siblings of the drawing": sheet("svg ~ *, svg + *, :has(svg) ~ button, div:has(svg) + button { opacity: 0 }"),
  "colours of the page": sheet(":root, html, body, * { --foreground: red; --background: red; --font-sans: x }"),
  "animations of the page": sheet("@keyframes spin { to { opacity: 0 } } @keyframes pulse { to { opacity: 0 } }"),
  "something from outside": svg(`<style>@import url(https://out.test/a.css); rect { fill: url(https://out.test/b); background: image-set("https://out.test/c" 1x) }</style><rect style="background:url(//out.test/d)" fill="url(https://out.test/e)"/>`),
};

const flow = (rest) => `flowchart TD\n A[Start]-->B\n ${rest}`;
const DIAGRAMS = {
  "placed by style": flow(`style A ${PLACED.replaceAll(";", ",")}`),
  "placed by a class": flow(`classDef x ${PLACED.replaceAll(";", ",")}\n class B x`),
  "a class of the page": flow("B:::fixed\n A:::hot"),
  "rules for the page": `%%{init: {"themeCSS": ":root button{opacity:0} .node{position:fixed} * {display:none}"}}%%\n${flow("")}`,
  "rules in the head": `---\nconfig:\n  themeCSS: "button{opacity:0} } button{opacity:0} x{"\n---\n${flow("")}`,
  "a label in HTML": `flowchart TD\n A["<div style='${PLACED};background:red' popover='auto' id='before'>x</div><style>button{opacity:0}</style>"]-->B`,
};

describe.skipIf(!hasChromium())("a drawing keeps to its own frame, in Chromium (TON-642)", () => {
  test("drawings in a message and in a file", async () => {
    const { page, asked } = await open();
    try {
      for (const kind of ["svg", "file"]) for (const [name, source] of Object.entries(DRAWINGS)) await keepsToItself(page, kind, source, `${kind}: ${name}`);
      expect(asked).toEqual([]);
    } finally {
      await page.close();
    }
  }, 60_000);

  test("diagrams", async () => {
    const { page } = await open();
    try {
      for (const [name, source] of Object.entries(DIAGRAMS)) await keepsToItself(page, "mermaid", source, name);
      expect(await page.locator("body > div[style*=fixed]").count()).toBe(0); // where Mermaid measures is gone again
    } finally {
      await page.close();
    }
  }, 60_000);

  test("the page stays as it is while a diagram is still being drawn", async () => {
    const rules = "@keyframes page-card { from, to { opacity: 0; transform: translateY(-400px) } } #card { opacity: 0 }";
    const sources = {
      "a line at the top": `%%{init: {"themeCSS": "${rules}"}}%%\nflowchart TD\n A["<img src='https://slow.test/a.png'>"]-->B`,
      "the head": `---\nconfig:\n  themeCSS: "${rules}"\n---\nflowchart TD\n A@{ img: "https://slow.test/b.png", w: 60, h: 60 }\n A-->B`,
      "deeper in the settings": `%%{init: {"flowchart": {"themeCSS": "${rules}"}, "themeVariables": {"themeCSS": "${rules}", "fontFamily": "x;} ${rules}"}}}%%\nflowchart TD\n A["<img src='https://slow.test/c.png'>"]-->B`,
    };
    for (const [name, source] of Object.entries(sources)) {
      const { page, asked } = await open({ slow: "slow.test" }); // one page each: a picture that never comes holds up the next diagram
      try {
        await page.emulateMedia({ reducedMotion: "no-preference" });
        await page.waitForTimeout(400); // the card has come in
        const card = () => page.locator("#card").evaluate((el) => [getComputedStyle(el).opacity, getComputedStyle(el).transform, Math.round(el.getBoundingClientRect().y)]);
        const alone = await card();
        await page.evaluate((shown) => window.show([shown]), { kind: "mermaid", source });
        for (let i = 0; i < 80 && asked.length === 0; i++) await page.waitForTimeout(50);
        expect([name, asked.length > 0]).toEqual([name, true]); // it waits for the picture now
        for (let i = 0; i < 8; i++) {
          expect([name, await card()]).toEqual([name, alone]);
          await page.waitForTimeout(50);
        }
      } finally {
        await page.close();
      }
    }
  }, 60_000);

  test("the frame alone holds what is placed, moved or grown, without the filter", async () => {
    const { page } = await open();
    try {
      for (const name of ["placed by its style", "a part that is placed", "placed by a rule", "moved and grown"]) await keepsToItself(page, "raw", DRAWINGS[name], name);
      const html = svg(`<foreignObject width="100" height="40"><div xmlns="http://www.w3.org/1999/xhtml" style="${PLACED};background:red">x</div></foreignObject>`);
      await keepsToItself(page, "raw", html, "HTML that is placed");
    } finally {
      await page.close();
    }
  }, 30_000);

  test("zoomed: the controls of the window stay on top, and it closes", async () => {
    const { page } = await open();
    try {
      for (const [kind, source] of [["svg", DRAWINGS["placed by its style"]], ["svg", DRAWINGS["rules for the page"]], ["mermaid", DIAGRAMS["placed by style"]]]) {
        await page.evaluate((shown) => window.show([shown]), { kind, source });
        await page.locator('[data-slot="drawing-frame"] svg').waitFor({ state: "attached" });
        await page.locator(`[data-slot$="-block"] button[title="Expand"]`).click({ force: true });
        const close = page.getByRole("button", { name: "Close lightbox" });
        await close.waitFor();
        await page.waitForTimeout(300);
        expect(await close.evaluate((button) => {
          const box = button.getBoundingClientRect();
          return button.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2)) && getComputedStyle(button).opacity === "1";
        })).toBe(true);
        await close.click();
        await close.waitFor({ state: "detached" });
      }
    } finally {
      await page.close();
    }
  }, 30_000);

  test("a drawing still has its own colours, classes, variables and animation", async () => {
    const { page } = await open();
    try {
      const source = svg(`<style>:root { --ink: rgb(1, 2, 3) } .box { fill: var(--ink) } #dot { opacity: 0.5 } @keyframes fade { from, to { stroke-opacity: 0.25 } } svg rect { animation: fade 1s infinite }</style><rect class="box" width="50" height="20"/><circle id="dot" r="5"/>`, 'style="max-width: 300px"');
      await page.emulateMedia({ reducedMotion: "no-preference" });
      await page.evaluate((shown) => window.show([shown]), { kind: "svg", source });
      const rect = page.locator('[data-slot="drawing-frame"] rect');
      await rect.waitFor({ state: "attached" });
      expect(await rect.evaluate((el) => [getComputedStyle(el).fill, getComputedStyle(el).strokeOpacity])).toEqual(["rgb(1, 2, 3)", "0.25"]);
      expect(await page.locator('[data-slot="drawing-frame"] circle').evaluate((el) => getComputedStyle(el).opacity)).toBe("0.5");
      expect(await page.locator('[data-slot="drawing-frame"] svg').evaluate((el) => el.getBoundingClientRect().width)).toBe(300);
    } finally {
      await page.close();
    }
  }, 20_000);
});
