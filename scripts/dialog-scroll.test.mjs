import { describe, expect, test } from "bun:test";
import fs from "node:fs";
import path from "node:path";
import { chromium } from "playwright";

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const DIALOG_TSX = path.join(REPO_ROOT, "packages/ui/components/ui/dialog.tsx");
const WS_DIALOG_TSX = path.join(
  REPO_ROOT,
  "packages/views/workstreams/workstreams-lark-connect-dialog.tsx",
);
const WEB_ASSETS = path.join(REPO_ROOT, "apps/web/dist/assets");

function findWebCss() {
  if (!fs.existsSync(WEB_ASSETS)) return null;
  const cssFile = fs
    .readdirSync(WEB_ASSETS)
    .find((name) => name.startsWith("index-") && name.endsWith(".css"));
  return cssFile ? fs.readFileSync(path.join(WEB_ASSETS, cssFile), "utf8") : null;
}

function findChromium() {
  const pwPath = chromium.executablePath();
  if (pwPath && fs.existsSync(pwPath)) return pwPath;
  const macChrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
  if (fs.existsSync(macChrome)) return macChrome;
  return null;
}

const SCOPES = [
  "im:message.p2p_msg:readonly",
  "im:message.group_at_msg:readonly",
  "im:message:readonly",
  "im:message:send_as_bot",
  "im:resource",
  "im:message.reactions:write_only",
  "contact:user.base:readonly",
  "contact:user.basic_profile:readonly",
  "im:chat:readonly",
].join(", ");

const FALLBACK_CSS = `
  *, *::before, *::after { box-sizing: border-box; }
  body { margin: 0; font-family: system-ui, -apple-system, sans-serif; font-size: 13px; }
  .fixed { position: fixed; }
  .absolute { position: absolute; }
  .top-1\\/2 { top: 50%; }
  .left-1\\/2 { left: 50%; }
  .-translate-x-1\\/2 { --tw-tx: -50%; translate: var(--tw-tx, 0) var(--tw-ty, 0); }
  .-translate-y-1\\/2 { --tw-ty: -50%; translate: var(--tw-tx, 0) var(--tw-ty, 0); }
  .z-50 { z-index: 50; }
  .grid { display: grid; }
  .grid-cols-\\[minmax\\(0\\,1fr\\)\\] { grid-template-columns: minmax(0, 1fr); }
  .flex { display: flex; }
  .flex-col { flex-direction: column; }
  .flex-1 { flex: 1 1 0%; }
  .shrink-0 { flex-shrink: 0; }
  .min-h-0 { min-height: 0; }
  .min-w-0 { min-width: 0; }
  .gap-0 { gap: 0; }
  .gap-1\\.5 { gap: 6px; }
  .gap-3 { gap: 12px; }
  .gap-4 { gap: 16px; }
  .w-full { width: 100%; }
  .max-w-\\[calc\\(100\\%-2rem\\)\\] { max-width: calc(100% - 2rem); }
  .max-h-\\[calc\\(100dvh-2rem\\)\\] { max-height: calc(100dvh - 2rem); }
  .overflow-hidden { overflow: hidden; }
  .overflow-x-hidden { overflow-x: hidden; }
  .overflow-y-auto { overflow-y: auto; }
  .overscroll-contain { overscroll-behavior: contain; }
  .p-0 { padding: 0; }
  .p-4 { padding: 16px; }
  .px-3 { padding-inline: 12px; }
  .px-4 { padding-inline: 16px; }
  .py-2\\.5 { padding-block: 10px; }
  .py-3 { padding-block: 12px; }
  .pt-1 { padding-top: 4px; }
  .pt-4 { padding-top: 16px; }
  .pb-3 { padding-bottom: 12px; }
  .pb-4 { padding-bottom: 16px; }
  .pr-8 { padding-right: 32px; }
  .m-0 { margin: 0; }
  .-mx-4 { margin-inline: -16px; }
  .-mb-4 { margin-bottom: -16px; }
  .top-2\\.5 { top: 10px; }
  .right-2\\.5 { right: 10px; }
  .break-words { overflow-wrap: break-word; }
  .\\[overflow-wrap\\:anywhere\\] { overflow-wrap: anywhere; }
  .font-mono { font-family: ui-monospace, SFMono-Regular, monospace; }
  .border-\\[0\\.5px\\] { border: 0.5px solid #d4d4d8; }
  .border-t-\\[0\\.5px\\] { border-top: 0.5px solid #e4e4e7; }
  .bg-popover { background: #ffffff; }
  .rounded-xl { border-radius: 12px; }
  .grid-cols-1 { grid-template-columns: repeat(1, minmax(0, 1fr)); }
  @media (min-width: 640px) {
    .sm\\:max-w-\\[480px\\] { max-width: 480px; }
    .sm\\:grid-cols-2 { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  }
`;

const chromiumBin = findChromium();

describe.skipIf(!chromiumBin)("Dialog scroll jitter & horizontal overflow regression (Chromium)", () => {
  test(
    "Feishu manual connect dialog and default DialogContent scroll monotonically with zero horizontal overflow or rect jitter",
    async () => {
      // Sanity-check source files still carry the scroll-safe primitives under test.
      const dialogSrc = fs.readFileSync(DIALOG_TSX, "utf8");
      const wsSrc = fs.readFileSync(WS_DIALOG_TSX, "utf8");
      expect(dialogSrc).toContain("overflow-x-hidden overflow-y-auto overscroll-contain");
      expect(dialogSrc).toContain("grid-cols-[minmax(0,1fr)]");
      expect(wsSrc).toContain('data-slot="dialog-body"');
      expect(wsSrc).toContain("[overflow-wrap:anywhere]");

      const css = findWebCss() ?? FALLBACK_CSS;
      const browser = await chromium.launch({
        executablePath: chromiumBin,
        headless: true,
        ignoreDefaultArgs: ["--hide-scrollbars"],
        args: ["--force-device-scale-factor=2"],
      });

      try {
        const context = await browser.newContext({
          viewport: { width: 1280, height: 420 },
          deviceScaleFactor: 2,
        });
        const page = await context.newPage();

        const html = `<!doctype html><html><head><style>${css}
          /* Force classic layout-consuming 6px scrollbars to catch width/height oscillation loops. */
          * { scrollbar-width: auto !important; scrollbar-color: auto !important; }
          *::-webkit-scrollbar { width: 6px; height: 6px; }
          *::-webkit-scrollbar-thumb { background: rgba(0,0,0,0.2); border-radius: 3px; }
        </style></head><body>
          <div
            data-slot="dialog-content"
            class="fixed top-1/2 left-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-full max-w-[calc(100%-2rem)] -translate-x-1/2 -translate-y-1/2 flex-col gap-0 overflow-hidden rounded-xl border-[0.5px] border-border-2 bg-popover p-0 text-body text-popover-foreground sm:max-w-[480px]"
          >
            <div data-slot="dialog-header" class="flex min-w-0 shrink-0 flex-col gap-1.5 px-4 pt-4 pb-3">
              <h2 data-slot="dialog-title" class="pr-8 font-medium">Use an existing Feishu app</h2>
              <p data-slot="dialog-description">Connect one custom app to serve all workstreams in this workspace.</p>
            </div>
            <form class="flex min-h-0 flex-1 flex-col">
              <div
                data-slot="dialog-body"
                class="flex min-h-0 flex-1 flex-col gap-4 overflow-x-hidden overflow-y-auto overscroll-contain px-4 pt-1 pb-4"
              >
                <ol class="flex min-w-0 flex-col gap-1.5 rounded-lg border-[0.5px] px-3 py-2.5" style="margin:0;list-style:none">
                  <li class="min-w-0 break-words">1. Create a custom app at <a href="https://open.feishu.cn/app">open.feishu.cn/app</a> and enable the Bot capability.</li>
                  <li class="min-w-0 break-words">2. Scopes: <code class="font-mono [overflow-wrap:anywhere]">${SCOPES}</code>.</li>
                  <li class="min-w-0 break-words">3. Events: <code class="font-mono [overflow-wrap:anywhere]">im.message.receive_v1</code> over long connection, then publish.</li>
                </ol>
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div class="flex min-w-0 flex-col gap-1.5"><label>Cloud</label><button type="button" style="height:32px">Feishu 飞书</button></div>
                  <div class="flex min-w-0 flex-col gap-1.5"><label>Bot name (optional)</label><input style="height:32px" placeholder="Workstreams" /></div>
                </div>
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div class="flex min-w-0 flex-col gap-1.5"><label>App ID</label><input style="height:32px" placeholder="cli_a1b2c3..." /></div>
                  <div class="flex min-w-0 flex-col gap-1.5"><label>App Secret</label><input type="password" style="height:32px" placeholder="App secret" /></div>
                </div>
              </div>
              <div data-slot="dialog-footer" class="m-0 flex shrink-0 items-center justify-end gap-2 border-t-[0.5px] px-4 py-3">
                <button type="button" style="height:28px">Cancel</button>
                <button type="submit" style="height:28px">Connect app</button>
              </div>
            </form>
            <button data-slot="dialog-close" type="button" class="absolute top-2.5 right-2.5" style="width:28px;height:28px">×</button>
          </div>
        </body></html>`;

        await page.setContent(html, { waitUntil: "load" });

        for (const viewport of [
          { width: 1440, height: 900 },
          { width: 1280, height: 420 },
          { width: 320, height: 440 },
        ]) {
          await page.setViewportSize(viewport);
          await page.waitForTimeout(30);

          const dialog = page.locator('[data-slot="dialog-content"]');
          const body = page.locator('[data-slot="dialog-body"]');

          // 1. No horizontal overflow on dialog, form, or scroll body
          const init = await dialog.evaluate((el) => {
            const scroller = el.querySelector('[data-slot="dialog-body"]');
            const form = el.querySelector("form");
            return {
              dialogOverflowX: el.scrollWidth - el.clientWidth,
              bodyOverflowX: scroller.scrollWidth - scroller.clientWidth,
              bodyOverflowY: scroller.scrollHeight - scroller.clientHeight,
              formOverflowX: form.scrollWidth - form.clientWidth,
              formOverflowY: form.scrollHeight - form.clientHeight,
            };
          });
          expect(init.dialogOverflowX).toBeLessThanOrEqual(0);
          expect(init.bodyOverflowX).toBeLessThanOrEqual(0);
          expect(init.formOverflowX).toBeLessThanOrEqual(0);
          expect(init.formOverflowY).toBeLessThanOrEqual(0);

          // 2. Wheel scroll down monotonically with zero horizontal drift or rect jitter
          const box = await body.boundingBox();
          await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
          const tracePromise = dialog.evaluate((el) => {
            const scroller = el.querySelector('[data-slot="dialog-body"]');
            return new Promise((resolve) => {
              const samples = [];
              const start = performance.now();
              function tick() {
                const r = el.getBoundingClientRect();
                samples.push({
                  st: scroller.scrollTop,
                  sl: scroller.scrollLeft,
                  overflowX: scroller.scrollWidth - scroller.clientWidth,
                  rect: `${Math.round(r.x * 10)},${Math.round(r.y * 10)},${Math.round(r.width * 10)},${Math.round(r.height * 10)}`,
                });
                if (performance.now() - start < 500) requestAnimationFrame(tick);
                else resolve(samples);
              }
              requestAnimationFrame(tick);
            });
          });

          for (let i = 0; i < 8; i++) {
            await page.mouse.wheel(0, 35);
            await page.waitForTimeout(35);
          }
          const samples = await tracePromise;

          let reversals = 0;
          for (let i = 1; i < samples.length; i++) {
            if (samples[i].st < samples[i - 1].st - 0.5) reversals++;
            expect(samples[i].sl).toBe(0);
            expect(samples[i].overflowX).toBeLessThanOrEqual(0);
          }
          expect(reversals).toBe(0);
          expect(new Set(samples.map((s) => s.rect)).size).toBe(1);

          // 3. On short viewports, body actually scrolled while header, close, and footer stayed pinned
          if (init.bodyOverflowY > 0) {
            expect(samples.at(-1).st).toBeGreaterThan(0);
            const pinned = await dialog.evaluate((el) => {
              const er = el.getBoundingClientRect();
              const ok = (sel) => {
                const r = el.querySelector(sel).getBoundingClientRect();
                return r.top >= er.top - 1 && r.bottom <= er.bottom + 1;
              };
              return {
                title: ok('[data-slot="dialog-title"]'),
                close: ok('[data-slot="dialog-close"]'),
                footer: ok('[data-slot="dialog-footer"]'),
              };
            });
            expect(pinned).toEqual({ title: true, close: true, footer: true });
          }

          // Reset scroll before next viewport
          await body.evaluate((el) => {
            el.scrollTop = 0;
          });
        }

        // 4. Verify shared default DialogContent (grid + overflow-x-hidden overflow-y-auto) also has zero horizontal overflow at 320px even with negative-margin DialogFooter
        await page.setViewportSize({ width: 320, height: 440 });
        await page.setContent(
          `<!doctype html><html><head><style>${css}
            * { scrollbar-width: auto !important; scrollbar-color: auto !important; }
            *::-webkit-scrollbar { width: 6px; height: 6px; }
          </style></head><body>
            <div
              data-slot="dialog-content"
              class="fixed top-1/2 left-1/2 z-50 grid max-h-[calc(100dvh-2rem)] w-full max-w-[calc(100%-2rem)] -translate-x-1/2 -translate-y-1/2 grid-cols-[minmax(0,1fr)] gap-4 overflow-x-hidden overflow-y-auto overscroll-contain rounded-xl border-[0.5px] bg-popover p-4 sm:max-w-[480px]"
            >
              <div data-slot="dialog-header" class="flex min-w-0 flex-col gap-1.5">
                <h2>Shared dialog</h2>
              </div>
              <div class="min-w-0 break-words">
                <code class="font-mono [overflow-wrap:anywhere]">${SCOPES}</code>
                <div style="height:420px"></div>
              </div>
              <div data-slot="dialog-footer" class="-mx-4 -mb-4 flex justify-end gap-2 border-t-[0.5px] px-4 py-3">
                <button type="button">Close</button>
              </div>
            </div>
          </body></html>`,
          { waitUntil: "load" },
        );
        const defaultMetrics = await page.locator('[data-slot="dialog-content"]').evaluate((el) => {
          el.scrollTop = 80;
          return {
            overflowX: el.scrollWidth - el.clientWidth,
            scrollLeft: el.scrollLeft,
            scrollTop: el.scrollTop,
          };
        });
        expect(defaultMetrics.overflowX).toBeLessThanOrEqual(0);
        expect(defaultMetrics.scrollLeft).toBe(0);
        expect(defaultMetrics.scrollTop).toBe(80);

        await context.close();
      } finally {
        await browser.close();
      }
    },
    30_000,
  );
});
