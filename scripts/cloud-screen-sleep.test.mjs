import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { hasChromium } from "./chat-motion-browser.mjs";
import { desktopServer, openBrowser, openTab } from "./cloud-screen-browser.mjs";

// TON-583 and TON-581: an open terminal or desktop says before its sandbox sleeps, only a key or a click wakes it, and what is
// typed during a break of the connection is not lost silently.

let built;
beforeAll(async () => {
  if (hasChromium()) built = await openBrowser();
}, 180_000);
afterAll(async () => {
  await built?.browser.close();
});

// A test that takes too long ends the browser, and with it every test after it.
const TIMEOUT = 20_000;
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
  }, TIMEOUT);

  test("it says that it sleeps, stays asleep, and one key wakes it", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready()); ws.say(prompt); }, [ready({ message: NEW }), prompt]], wake: woken }, async ({ page, seen, at, bar }) => {
      await at("connected");
      server.say(asleep);
      server.close(1000);
      await bar.getByText("Asleep. This shell has ended.").waitFor();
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
  }, TIMEOUT);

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
  }, TIMEOUT);

  test("a shell that goes on is still there after the sleep", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready({ keepsShell: true })); ws.say(prompt); }, [ready({ reattached: true, keepsShell: true })]], wake: woken }, async ({ page, seen, at, until, bar }) => {
      await at("connected");
      server.say(asleep);
      await bar.getByText("Asleep.", { exact: true }).waitFor();
      await page.keyboard.press("x");
      await at("connected");
      expect(seen.urls[1].get("pid")).toBe("7");
      await until("nothing typed is lost", () => seen.typed.join("") === "x");
    });
  }, TIMEOUT);

  test("only the click that opened the tab counts as one", async () => {
    await shell({ answers: [[ready()]], query: "?asked" }, async ({ seen, at }) => {
      await at("connected");
      expect(seen.urls[0].get("asked")).toBe("1");
    });
    await shell({ answers: [[ready()]] }, async ({ seen, at }) => {
      await at("connected");
      expect(seen.urls[0].get("asked")).toBe(null);
    });
  }, TIMEOUT);
});

/** Somebody else wakes the sandbox: the app hears first that it sleeps and then that it runs. */
async function wakeElsewhere(page, seen) {
  await page.evaluate(() => window.setSandboxState("paused"));
  await page.evaluate(() => new Promise((shown) => requestAnimationFrame(() => setTimeout(shown, 50)))); // else React sees only the last of the two
  seen.state = "running";
  await page.evaluate(() => window.setSandboxState("running"));
}

describe.skipIf(!hasChromium())("a terminal that connects again by itself (TON-583, review of #543)", () => {
  const slept = [(ws) => { slept.server = ws; ws.say(ready()); ws.say(prompt); }];

  test("it doesn't take the keyboard from the chat", async () => {
    await shell({ answers: [slept[0], [ready({ pid: 8, message: NEW }), prompt]], query: "?beside" }, async ({ page, seen, at, bar }) => {
      await at("connected");
      slept.server.say(asleep);
      await bar.waitFor();
      const chat = page.getByLabel("Chat");
      await chat.click();
      await page.keyboard.type("first ");
      await wakeElsewhere(page, seen);
      await at("connected");
      await page.waitForTimeout(200);
      await page.keyboard.type("second");
      expect([await chat.inputValue(), seen.typed, seen.wakes]).toEqual(["first second", [], []]);
    });
  }, TIMEOUT);

  test("a paste that was asked for in the earlier shell doesn't go into the new one", async () => {
    await shell({ answers: [slept[0], [ready({ pid: 8, message: NEW }), prompt]] }, async ({ page, seen, at, bar }) => {
      await at("connected");
      await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: { readText: () => new Promise((r) => { window.provide = () => r("rm -r old\n"); }) } }));
      await page.keyboard.press("Control+Shift+v");
      slept.server.say(asleep);
      await bar.waitFor();
      await wakeElsewhere(page, seen);
      await at("connected");
      await page.evaluate(() => window.provide());
      await page.waitForTimeout(200);
      expect([seen.typed, seen.wakes]).toEqual([[], []]);
    });
  }, TIMEOUT);

  for (const late of ["old text", "", null]) {
    test(`a paste for the earlier shell takes nothing from the line at the new one (${JSON.stringify(late)})`, async () => {
      await shell({ answers: [slept[0], [ready({ pid: 8, message: NEW }), prompt]] }, async ({ page, seen, at, until, bar }) => {
        await at("connected");
        await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: { readText: () => new Promise((r) => { window.provide = r; }) } }));
        await page.keyboard.press("Control+Shift+v");
        slept.server.say(asleep);
        await bar.waitFor();
        await wakeElsewhere(page, seen);
        await at("connected");
        await page.locator(".xterm-screen").click({ force: true });
        await page.keyboard.type("echo ");
        await page.evaluate((text) => window.provide(text), late);
        await page.keyboard.type("date");
        await page.keyboard.press("Enter");
        await until("the whole line", () => seen.typed.join("").endsWith("\r"));
        expect(seen.typed.join("")).toBe("echo date\r");
      });
    }, TIMEOUT);
  }

  test("a panel that is opened again still knows that its shell goes on", async () => {
    await shell({ answers: [(ws) => { slept.server = ws; ws.say(ready({ keepsShell: true })); ws.say(prompt); }, [asleep], [ready({ reattached: true, keepsShell: true })]], wake: woken }, async ({ page, seen, at, bar }) => {
      await at("connected");
      slept.server.say(asleep);
      await bar.waitFor();
      await page.evaluate(() => window.setPanelOpen(false));
      await page.locator('[data-slot="shell-tab"]').waitFor({ state: "detached" });
      await page.evaluate(() => window.setPanelOpen(true));
      await bar.getByText("Asleep.", { exact: true }).waitFor();
      await page.getByRole("button", { name: "Wake", exact: true }).click();
      await at("connected");
      expect(seen.urls.map((q) => q.get("pid"))).toEqual([null, "7", "7"]);
    });
  }, TIMEOUT);

  test("a sandbox that is not ready yet is tried again, and the shell gets what was typed", async () => {
    const notReady = (ws) => { ws.say({ type: "error", code: "sandbox_not_ready", message: "sandbox is resuming" }); ws.close(1000); };
    await shell({ answers: [slept[0], notReady, [ready({ reattached: true })]] }, async ({ page, seen, at, until }) => {
      await at("connected");
      seen.state = "running";
      slept.server.close();
      await at("reconnecting");
      await page.keyboard.type("ls");
      await until("a third connection", () => seen.sockets === 3);
      await at("connected");
      await until("the shell gets it", () => seen.typed.join("") === "ls");
      expect(seen.wakes).toEqual([]);
    });
  }, TIMEOUT);

  test("a key that came too late is said", async () => {
    await shell({ answers: [slept[0]] }, async ({ page, at, bar }) => {
      await at("connected");
      slept.server.say({ ...asleep, unsent: true });
      await bar.waitFor();
      await page.getByText("Your last input came too late and was not sent.").waitFor();
    });
  }, TIMEOUT);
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
  }, TIMEOUT);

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
  }, TIMEOUT);

  test("a sandbox that slept meanwhile is not woken by that", async () => {
    let server;
    await shell({ answers: [(ws) => { server = ws; ws.say(ready()); ws.say(prompt); }] }, async ({ page, seen, at, bar }) => {
      await at("connected");
      server.close();
      await bar.getByText("Asleep.").waitFor();
      await page.waitForTimeout(1500);
      expect({ sockets: seen.sockets, wakes: seen.wakes }).toEqual({ sockets: 1, wakes: [] });
    });
  }, TIMEOUT);
});

describe.skipIf(!hasChromium())("a desktop and the sleep (TON-583)", () => {
  test("a page that is loaded again wakes nothing, and a click does", async () => {
    const server = desktopServer();
    const { page, seen } = await openTab(built, { query: "?desktop&paused", desktop: server, wake: woken });
    try {
      await page.getByText("Asleep.", { exact: true }).waitFor();
      await page.waitForTimeout(500);
      expect({ posts: seen.posts, opened: server.opened }).toEqual({ posts: [], opened: undefined });
      await page.getByText("Asleep.", { exact: true }).click();
      await page.locator('[data-slot="desktop-status-badge"]').getByText("Live", { exact: true }).waitFor();
      expect(seen.wakes).toEqual([{ source: "manual" }]);
      expect(server.urls.map((q) => q.get("asked"))).toEqual(["1"]);
    } finally {
      await page.close();
      server.stop(true);
    }
  }, TIMEOUT);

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
      await page.getByText("Asleep. Open programs have ended.").waitFor();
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
  }, TIMEOUT);
});
