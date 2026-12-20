import { describe, expect, test } from "bun:test";
import fs from "node:fs";
import path from "node:path";
import { chromium } from "playwright";
import {
  SHELL_TERMINAL_FONT_FAMILY,
  SHELL_TERMINAL_FONT_SIZE,
  SHELL_TERMINAL_LINE_HEIGHT,
} from "./shell-model";

const REPO_ROOT = path.resolve(import.meta.dir, "../../..");
const XTERM_JS = path.join(REPO_ROOT, "packages/views/node_modules/@xterm/xterm/lib/xterm.js");
const XTERM_CSS = path.join(REPO_ROOT, "packages/views/node_modules/@xterm/xterm/css/xterm.css");
const FIT_JS = path.join(REPO_ROOT, "packages/views/node_modules/@xterm/addon-fit/lib/addon-fit.js");
const FONT_WOFF2 = path.join(
  REPO_ROOT,
  "packages/ui/assets/fonts/JetBrainsMonoNerdFontMono-Regular.woff2",
);

function hasChromiumBinary(): boolean {
  try {
    return fs.existsSync(chromium.executablePath());
  } catch {
    return false;
  }
}

describe("ShellTab xterm viewport geometry (TON-250)", () => {
  test("bottom prompt row fits 100% inside zero-padding xterm mount across viewport heights after fonts load", async () => {
    if (!hasChromiumBinary() || !fs.existsSync(XTERM_JS) || !fs.existsSync(FIT_JS)) {
      return;
    }

    const xtermJs = fs.readFileSync(XTERM_JS, "utf8");
    const xtermCss = fs.readFileSync(XTERM_CSS, "utf8");
    const fitJs = fs.readFileSync(FIT_JS, "utf8");
    const fontB64 = fs.readFileSync(FONT_WOFF2).toString("base64");

    const browser = await chromium.launch({ headless: true });
    try {
      const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
      await page.setContent(`
        <!doctype html>
        <html>
          <head>
            <style>
              *, *::before, *::after { box-sizing: border-box; }
              @font-face {
                font-family: "JetBrainsMono Nerd Font Mono";
                src: url(data:font/woff2;base64,${fontB64}) format("woff2");
                font-weight: 400;
                font-style: normal;
              }
              html, body { margin: 0; padding: 0; height: 100%; background: #fbfbfc; }
              ${xtermCss}
              #panel {
                display: flex;
                flex-direction: column;
                width: 620px;
                height: 700px;
                overflow: hidden;
              }
              [data-slot="shell-terminal-frame"] {
                display: flex;
                flex: 1 1 0%;
                min-height: 0;
                flex-direction: column;
                overflow: hidden;
                padding: 10px 12px 12px 12px;
              }
              [data-slot="shell-terminal"] {
                width: 100%;
                height: 100%;
                min-height: 0;
                flex: 1 1 0%;
                overflow: hidden;
              }
            </style>
          </head>
          <body>
            <div id="panel">
              <div data-slot="shell-terminal-frame">
                <div id="term" data-slot="shell-terminal"></div>
              </div>
            </div>
          </body>
        </html>
      `);
      await page.addScriptTag({ content: xtermJs });
      await page.addScriptTag({ content: fitJs });

      const results = await page.evaluate(
        async ({ fontFamily, fontSize, lineHeight }) => {
          const w = window as unknown as {
            Terminal: new (opts: Record<string, unknown>) => {
              cols: number;
              rows: number;
              loadAddon: (a: unknown) => void;
              open: (el: HTMLElement) => void;
              write: (s: string, cb?: () => void) => void;
              clearTextureAtlas: () => void;
              _core?: { _charSizeService?: { measure?: () => void } };
            };
            FitAddon: { FitAddon: new () => { fit: () => void } };
          };
          const panel = document.getElementById("panel")!;
          const frame = document.querySelector('[data-slot="shell-terminal-frame"]') as HTMLElement;
          const container = document.getElementById("term")!;
          const term = new w.Terminal({
            fontFamily,
            fontSize,
            lineHeight,
            letterSpacing: 0,
            scrollback: 5000,
          });
          const fit = new w.FitAddon.FitAddon();
          term.loadAddon(fit);
          term.open(container);
          fit.fit();

          await document.fonts.ready;
          term._core?._charSizeService?.measure?.();
          term.clearTextureAtlas();
          fit.fit();

          const writeAsync = (data: string) =>
            new Promise<void>((resolve) => term.write(data, resolve));

          const heights = [401, 537, 683, 820];
          const measurements: Array<{
            panelHeight: number;
            cols: number;
            rows: number;
            paddingTop: string;
            paddingBottom: string;
            paddingLeft: string;
            paddingRight: string;
            frameBottom: number;
            containerBottom: number;
            screenBottom: number;
            lastRowBottom: number;
            lastRowText: string;
          }> = [];

          for (const h of heights) {
            panel.style.height = `${h}px`;
            await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
            fit.fit();
            await writeAsync("\x1b[2J\x1b[H");
            const lines: string[] = [];
            for (let i = 1; i < term.rows; i += 1) {
              lines.push(`line ${String(i).padStart(2, "0")}  PID 39 user zsh  /workspace`);
            }
            await writeAsync(`${lines.join("\r\n")}\r\nuser@cloud:/workspace% `);
            await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));

            const cs = getComputedStyle(container);
            const frameRect = frame.getBoundingClientRect();
            const containerRect = container.getBoundingClientRect();
            const screenEl = container.querySelector(".xterm-screen") as HTMLElement;
            const screenRect = screenEl.getBoundingClientRect();
            const rowEls = container.querySelectorAll(".xterm-rows > div");
            const lastRow = rowEls[rowEls.length - 1] as HTMLElement | undefined;
            const lastRowRect = lastRow ? lastRow.getBoundingClientRect() : screenRect;

            measurements.push({
              panelHeight: h,
              cols: term.cols,
              rows: term.rows,
              paddingTop: cs.paddingTop,
              paddingBottom: cs.paddingBottom,
              paddingLeft: cs.paddingLeft,
              paddingRight: cs.paddingRight,
              frameBottom: frameRect.bottom,
              containerBottom: containerRect.bottom,
              screenBottom: screenRect.bottom,
              lastRowBottom: lastRowRect.bottom,
              lastRowText: lastRow?.textContent?.trim() ?? "",
            });
          }
          return measurements;
        },
        {
          fontFamily: SHELL_TERMINAL_FONT_FAMILY,
          fontSize: SHELL_TERMINAL_FONT_SIZE,
          lineHeight: SHELL_TERMINAL_LINE_HEIGHT,
        },
      );

      for (const m of results) {
        expect(m.paddingTop).toBe("0px");
        expect(m.paddingBottom).toBe("0px");
        expect(m.paddingLeft).toBe("0px");
        expect(m.paddingRight).toBe("0px");
        expect(m.rows).toBeGreaterThanOrEqual(20);
        expect(m.screenBottom).toBeLessThanOrEqual(m.containerBottom + 0.5);
        expect(m.lastRowBottom).toBeLessThanOrEqual(m.containerBottom + 0.5);
        expect(m.containerBottom).toBeLessThanOrEqual(m.frameBottom - 11.5);
      }
    } finally {
      await browser.close();
    }
  }, 30_000);
});
