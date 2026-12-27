import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { hasChromium } from "./chat-motion-browser.mjs";
import { desktopServer, openBrowser, openTab } from "./cloud-screen-browser.mjs";

// TON-583 and TON-581: an open terminal or desktop says before its sandbox sleeps, only a key or a click wakes it, and what is
// typed during a break of the connection is not lost silently.

let built;
beforeAll(async () => {
  if (hasChromium()) built = await openBrowser();
}, 30_000);
afterAll(async () => {
  await built?.browser.close();
});

const NEW = "The earlier shell has ended. This is a new one in the same folder.";
const prompt = Buffer.from("node@cloud:/workspace$ ");
const ready = (more = {}) => ({ type: "ready", pid: 7, cwd: "/workspace", ...more });
const asleep = { type: "error", code: "sandbox_sleeping", message: "Machine is sleeping" };
const woken = { json: { id: "sbx_1", state: "running" } };

/** Opens the terminal and closes it again, whatever happens. */
async function shell(options, run) {
  const { page, seen } = await openTab(built, options);
  const at = (phase) => page.locator(`[data-slot="shell-tab"][data-phase="${phase}"]`).waitFor();
  const until = async (what, ok) => {
    for (const end = Date.now() + 4000; !ok(); await new Promise((r) => setTimeout(r, 20))) if (Date.now() > end) throw new Error(`never: ${what} ${JSON.stringify(seen)}`);
  };
  try {
    await run({ page, seen, at, until, pill: page.locator('[data-slot="sleep-pill"]'), bar: page.locator('[data-slot="shell-status-bar"]') });
  } finally {
    await page.close();
  }
}

describe.skipIf(!hasChromium())("a terminal before and after its sandbox sleeps (TON-583)", () => {
  test("two minutes before there is one line, and any key takes it away", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready()); ws.say(prompt); }] }, async ({ page, seen, at, until, pill }) => {
      await at("connected");
      await page.keyboard.press("Shift");
      server.say({ type: "sleeps", sleepsIn: 120, ends: true });
      await pill.getByText("Any key keeps this shell, else it ends").waitFor();
      expect(seen.frames.filter((f) => f.type === "here")).toEqual([]);
      await page.keyboard.press("Shift"); // types nothing
      await until("the key is told", () => seen.frames.some((f) => f.type === "here"));
      server.say({ type: "sleeps" });
      await pill.waitFor({ state: "detached" });
    });
  });

  test("it says that it sleeps, stays asleep, and one key wakes it", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready()); ws.say(prompt); }, [ready({ message: NEW }), prompt]], wake: woken }, async ({ page, seen, at, bar }) => {
      await at("connected");
      server.say(asleep);
      server.close(1000);
      await bar.getByText("Asleep. This shell has ended. Any key wakes it.").waitFor();
      await page.waitForTimeout(1500);
      expect({ sockets: seen.sockets, wakes: seen.wakes }).toEqual({ sockets: 1, wakes: [] });
      await page.keyboard.press("x");
      await at("connected");
      await page.waitForTimeout(200);
      expect(seen.wakes).toEqual([{ source: "manual" }]);
      expect(seen.urls.map((q) => q.get("asked"))).toEqual([null, "1"]);
      expect(seen.typed).toEqual([]);
      expect(await page.locator(".xterm-rows").innerText()).not.toContain("was not sent");
    });
  });

  test("a click on the terminal wakes it too", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready()); ws.say(prompt); }, [ready({ message: NEW }), prompt]], wake: woken }, async ({ page, seen, at, bar }) => {
      await at("connected");
      server.say(asleep);
      await bar.waitFor();
      await page.locator('[data-slot="shell-terminal"]').click();
      await at("connected");
      expect(seen.wakes).toEqual([{ source: "manual" }]);
    });
  });

  test("a shell that goes on is still there after the sleep", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready({ keepsShell: true })); ws.say(prompt); }, [ready({ reattached: true, keepsShell: true })]], wake: woken }, async ({ page, seen, at, until, bar }) => {
      await at("connected");
      server.say(asleep);
      await bar.getByText("Asleep. Any key wakes it.").waitFor();
      await page.keyboard.press("x");
      await at("connected");
      expect(seen.urls[1].get("pid")).toBe("7");
      await until("nothing typed is lost", () => seen.typed.join("") === "x");
    });
  });

  test("only the click that opened the tab counts as one", async () => {
    await shell({ answers: [[ready()]], query: "?asked" }, async ({ seen, at }) => {
      await at("connected");
      expect(seen.urls[0].get("asked")).toBe("1");
    });
    await shell({ answers: [[ready()]] }, async ({ seen, at }) => {
      await at("connected");
      expect(seen.urls[0].get("asked")).toBe(null);
    });
  });
});

describe.skipIf(!hasChromium())("a terminal whose connection breaks (TON-581)", () => {
  test("it comes back by itself, however long that takes, and then the shell gets what was typed", async () => {
    let server;
    const away = (ws) => ws.close();
    const answers = [(ws) => { server = ws; ws.say(ready()); ws.say(prompt); }, away, away, away, away, away, [ready({ reattached: true, replays: true }), Buffer.from("node@cloud:/workspace$ missed meanwhile ")]];
    await shell({ answers, clock: true }, async ({ page, seen, at, until }) => {
      await at("connected");
      seen.state = "running";
      seen.down = true;
      server.close();
      await at("reconnecting");
      await page.keyboard.type("ls");
      await page.keyboard.press("Enter");
      await page.getByText("Reconnecting… What you type is kept.").waitFor();
      for (let n = 2; n <= 7; n += 1) {
        await page.clock.runFor(15_000);
        await until(`connection ${n}`, () => seen.sockets >= n);
      }
      await at("connected");
      await until("the shell gets it", () => seen.typed.join("") === "ls\r");
      expect({ wakes: seen.wakes, asked: seen.urls.slice(1).map((q) => q.get("asked")) }).toEqual({ wakes: [], asked: Array(6).fill(null) });
      await page.clock.runFor(500);
      const text = await page.locator(".xterm-rows").innerText();
      expect(text).toContain("missed meanwhile");
      expect(text.match(/node@cloud/g)).toHaveLength(1); // what the server sends again is there once
    });
  }, 15_000);

  test("a new shell gets nothing of it, and says so", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready()); ws.say(prompt); }, [ready({ pid: 8, message: NEW }), prompt]] }, async ({ page, seen, at }) => {
      await at("connected");
      seen.state = "running";
      server.close();
      await at("reconnecting");
      await page.keyboard.type(":q");
      await at("connected");
      await page.getByText("What you typed meanwhile was not sent.").waitFor();
      expect(seen.typed).toEqual([]);
    });
  });

  test("a sandbox that slept meanwhile is not woken by that", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready()); ws.say(prompt); }] }, async ({ page, seen, at, bar }) => {
      await at("connected");
      server.close();
      await bar.getByText("Asleep.").waitFor();
      await page.waitForTimeout(1500);
      expect({ sockets: seen.sockets, wakes: seen.wakes }).toEqual({ sockets: 1, wakes: [] });
    });
  });
});

describe.skipIf(!hasChromium())("a desktop and the sleep (TON-583)", () => {
  test("a page that is loaded again wakes nothing, and a click does", async () => {
    const server = desktopServer();
    const { page, seen } = await openTab(built, { query: "?desktop&paused", desktop: server, wake: woken });
    try {
      await page.getByText("Asleep. Any key wakes it.").waitFor();
      await page.waitForTimeout(500);
      expect({ posts: seen.posts, opened: server.opened }).toEqual({ posts: [], opened: undefined });
      await page.getByText("Asleep. Any key wakes it.").click();
      await page.locator('[data-slot="desktop-status-badge"]').getByText("Live", { exact: true }).waitFor();
      expect(seen.wakes).toEqual([{ source: "manual" }]);
      expect(server.urls.map((q) => q.get("asked"))).toEqual(["1"]);
    } finally {
      await page.close();
      server.stop(true);
    }
  });

  test("it has the same line, and the next key wakes it", async () => {
    const server = desktopServer();
    const { page, seen } = await openTab(built, { query: "?desktop&asked", desktop: server, wake: woken });
    const live = page.locator('[data-slot="desktop-status-badge"]').getByText("Live", { exact: true });
    try {
      await live.waitFor();
      server.say({ type: "sleeps", sleepsIn: 120, ends: true });
      await page.getByText("Any key keeps it awake, else open programs end").waitFor();
      await page.locator('[data-slot="desktop-canvas-host"] canvas').click({ force: true });
      for (const end = Date.now() + 4000; !server.frames.some((f) => f.type === "here"); await page.waitForTimeout(20)) if (Date.now() > end) throw new Error("the click is not told");
      server.say(asleep);
      await page.evaluate(() => window.setSandboxState("paused"));
      await page.getByText("Asleep. Open programs have ended. Any key wakes it.").waitFor();
      await page.keyboard.press("Shift");
      await page.waitForTimeout(200);
      expect(seen.wakes).toEqual([]);
      await page.keyboard.press("a");
      await live.waitFor();
      expect(seen.wakes).toHaveLength(1);
    } finally {
      await page.close();
      server.stop(true);
    }
  });
});
