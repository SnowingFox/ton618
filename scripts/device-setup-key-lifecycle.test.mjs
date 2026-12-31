import { expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";

// Headless Chromium tests for mounted setup-key lifecycle (H2, M4, M6, L2) with mocked HTTP.
test.skipIf(!existsSync(chromium.executablePath()))(
  "setup-key dialogs reset on workspace switch, ignore unrelated devices, recover from 503, and preserve Magpie ack (TON-334)",
  async () => {
    const entry = resolve(import.meta.dir, "../packages/views/machines/__tests__/device-setup-key.fixture.tsx");
    const build = await Bun.build({
      entrypoints: [entry],
      target: "browser",
      format: "esm",
      define: { "process.env.NODE_ENV": '"production"' },
    });
    if (!build.success) throw new AggregateError(build.logs);
    const script = await build.outputs.find((file) => file.path.endsWith(".js")).text();

    const browser = await chromium.launch();
    try {
      const studio = {
        nodeId: "device-studio",
        name: "Studio Mac",
        hostname: "studio.local",
        kind: "device",
        os: "darwin",
        arch: "arm64",
        access: "personal",
        ownerUserId: "owner",
        online: true,
        createdAt: "2026-12-21T00:00:00Z",
      };
      const unrelated = {
        ...studio,
        nodeId: "device-unrelated",
        name: "Unrelated Mac",
        hostname: "unrelated.local",
      };
      const facts = {
        nodeId: "device-studio",
        online: true,
        probed: true,
        agents: [{ harness: "claude-code", installed: true }],
        magpie: false,
        magpieChecked: true,
        magpieCheckable: true,
      };
      const downloadInfo = {
        source: "server",
        version: "0.2.6",
        productName: "TON 618",
        assets: [],
        pageUrl: "https://ton.example/downloads/desktop/",
        serverUrl: "https://ton.example",
        installScriptUrl: "https://ton.example/install.sh",
      };

      // ── Scenario 1: Onboarding workspace switch (H2: before resolution + late pending mint) + unrelated device isolation (M4) ──
      {
        const page = await browser.newPage();
        page.setDefaultTimeout(8_000);
        let devicesByWs = { "ws-a": [], "ws-b": [] };
        let statusById = {
          "sk-ws-a": { id: "sk-ws-a", status: "pending", expiresAt: "2099-01-01T00:00:00Z" },
          "sk-ws-b": { id: "sk-ws-b", status: "pending", expiresAt: "2099-01-01T00:00:00Z" },
        };
        const polledInB = [];

        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          const ws = route.request().headers()["x-workspace-id"] || "ws-a";
          if (url.pathname === "/") {
            return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
          }
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          if (url.pathname === "/api/auth/me") {
            return route.fulfill({
              json: {
                userId: "owner",
                kind: "user",
                role: "owner",
                activeWorkspaceId: ws,
                workspaceId: ws,
                workspaces: [
                  { id: "ws-a", role: "owner" },
                  { id: "ws-b", role: "owner" },
                ],
              },
            });
          }
          if (url.pathname === "/api/desktop/download") return route.fulfill({ json: downloadInfo });
          if (url.pathname === "/api/devices") return route.fulfill({ json: devicesByWs[ws] || [] });
          if (url.pathname === "/api/devices/setup-keys" && route.request().method() === "POST") {
            const id = ws === "ws-b" ? "sk-ws-b" : "sk-ws-a";
            const key = ws === "ws-b" ? "ton_dk_ws_b" : "ton_dk_ws_a";
            return route.fulfill({
              status: 201,
              json: { id, key, access: "personal", expiresAt: "2099-01-01T00:00:00Z", serverUrl: "https://ton.example" },
            });
          }
          if (url.pathname.startsWith("/api/devices/setup-keys/")) {
            const id = url.pathname.split("/").pop();
            if (ws === "ws-b") polledInB.push(id);
            if ((ws === "ws-b" && id === "sk-ws-a") || (ws === "ws-a" && id === "sk-ws-b")) {
              return route.fulfill({ status: 404, json: { code: "not_found", message: "setup key not found" } });
            }
            return route.fulfill({ json: statusById[id] });
          }
          if (url.pathname.endsWith("/facts")) return route.fulfill({ json: facts });
          return route.fulfill({ json: {} });
        });

        await page.goto("https://fixture.invalid/?mode=onboarding");
        await page.locator('[data-slot="onboarding-device-cli"]').click();
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_ws_a" }).waitFor();

        // M4: an unrelated device owned by the same user appears in ws-a while sk-ws-a is pending.
        devicesByWs["ws-a"] = [unrelated];
        await page.getByRole("button", { name: "Refresh devices" }).click();
        await page.waitForTimeout(300);
        await page.locator('[data-slot="pairing-waiting"]').filter({ hasText: "Waiting for your device…" }).waitFor();
        expect(await page.getByTestId("added").textContent()).toBe("");

        // H2: switching from ws-a to ws-b drops ws-a's command and mints + polls ws-b's key.
        await page.getByRole("button", { name: "Switch to B" }).click();
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_ws_b" }).waitFor();
        expect(await page.locator('[data-slot="pair-command"]').textContent()).not.toContain("ton_dk_ws_a");

        // Resolving ws-b's key shows Studio Mac and fires onAdded once.
        devicesByWs["ws-b"] = [studio];
        statusById["sk-ws-b"] = {
          id: "sk-ws-b",
          status: "already_paired",
          alreadyPaired: true,
          nodeId: studio.nodeId,
          device: studio,
          expiresAt: "2099-01-01T00:00:00Z",
        };
        await page
          .locator('[data-slot="pairing-connected"]')
          .filter({ hasText: "This computer is already connected as Studio Mac" })
          .waitFor();
        expect(await page.getByTestId("added").textContent()).toBe("Studio Mac");
        expect(polledInB.includes("sk-ws-a")).toBe(false);
        await page.close();
      }

      // ── Scenario 2: Transient 503 recovery without WS (M6) + unrelated device ignored (M4) ──
      {
        const page = await browser.newPage();
        page.setDefaultTimeout(12_000);
        let devices = [];
        let statusCalls = 0;

        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          if (url.pathname === "/") {
            return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
          }
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          if (url.pathname === "/api/auth/me") {
            return route.fulfill({
              json: { userId: "owner", kind: "user", role: "owner", activeWorkspaceId: "ws-a", workspaceId: "ws-a", workspaces: [{ id: "ws-a", role: "owner" }] },
            });
          }
          if (url.pathname === "/api/desktop/download") return route.fulfill({ json: downloadInfo });
          if (url.pathname === "/api/devices") return route.fulfill({ json: devices });
          if (url.pathname === "/api/devices/setup-keys" && route.request().method() === "POST") {
            return route.fulfill({
              status: 201,
              json: {
                id: "sk-503",
                key: "ton_dk_503",
                access: "personal",
                expiresAt: "2099-01-01T00:00:00Z",
                serverUrl: "https://ton.example",
              },
            });
          }
          if (url.pathname === "/api/devices/setup-keys/sk-503") {
            statusCalls += 1;
            // First 2 requests (initial + React Query retry) return 503; 3rd recovers with resolution.
            if (statusCalls <= 2) {
              return route.fulfill({ status: 503, json: { code: "unavailable", message: "temporarily unavailable" } });
            }
            devices = [unrelated, studio];
            return route.fulfill({
              json: {
                id: "sk-503",
                status: "already_paired",
                alreadyPaired: true,
                nodeId: studio.nodeId,
                device: studio,
                expiresAt: "2099-01-01T00:00:00Z",
              },
            });
          }
          if (url.pathname.endsWith("/facts")) return route.fulfill({ json: facts });
          return route.fulfill({ json: {} });
        });

        await page.goto("https://fixture.invalid/?mode=dialog");
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_503" }).waitFor();

        // Unrelated device appears while status is failing with 503: must NOT complete dialog.
        devices = [unrelated];
        await page.evaluate(() => window.dispatchEvent(new Event("fixture:refresh-devices")));
        await page.locator('[data-slot="pairing-waiting"]').filter({ hasText: "Waiting for your device…" }).waitFor();

        // Fallback backoff polling retries after the 503s and recovers automatically without WS!
        await page
          .locator('[data-slot="pairing-connected"]')
          .filter({ hasText: "This computer is already connected as Studio Mac" })
          .waitFor();
        expect(statusCalls).toBeGreaterThanOrEqual(3);
        await page.close();
      }

      // ── Scenario 3: Magpie preserves already-connected ack (L2), holds CLI across list+gateway refreshes (M4), and resets on workspace switch (H2) ──
      {
        const page = await browser.newPage();
        page.setDefaultTimeout(10_000);
        let devicesByWs = { "ws-a": [], "ws-b": [] };
        let gatewayByWs = {
          "ws-a": { connected: false, magpieReachable: false },
          "ws-b": { connected: false, magpieReachable: false },
        };
        let statusA = { id: "sk-mag-a", status: "pending", expiresAt: "2099-01-01T00:00:00Z" };
        let statusACalls = 0;

        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          const ws = route.request().headers()["x-workspace-id"] || "ws-a";
          if (url.pathname === "/") {
            return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
          }
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          if (url.pathname === "/api/auth/me") {
            return route.fulfill({
              json: {
                userId: "owner",
                kind: "user",
                role: "owner",
                activeWorkspaceId: ws,
                workspaceId: ws,
                workspaces: [
                  { id: "ws-a", role: "owner" },
                  { id: "ws-b", role: "owner" },
                ],
              },
            });
          }
          if (url.pathname === "/api/desktop/download") return route.fulfill({ json: downloadInfo });
          if (url.pathname === "/api/devices") return route.fulfill({ json: devicesByWs[ws] || [] });
          if (url.pathname === "/api/bootstrap") {
            return route.fulfill({ json: { projects: [], targets: [], providers: [], nodes: [] } });
          }
          if (url.pathname === "/api/providers" || url.pathname === "/api/models" || url.pathname === "/api/model-connections" || url.pathname === "/api/targets" || url.pathname === "/api/quotas" || url.pathname === "/api/threads") {
            return route.fulfill({ json: [] });
          }
          if (url.pathname === "/api/auth/providers") return route.fulfill({ json: { providers: [] } });
          if (url.pathname === "/api/github/status") return route.fulfill({ json: { connected: false } });
          if (url.pathname === "/api/gateway/status") return route.fulfill({ json: gatewayByWs[ws] || { connected: false, magpieReachable: false } });
          if (url.pathname === "/api/devices/setup-keys" && route.request().method() === "POST") {
            const id = ws === "ws-b" ? "sk-mag-b" : "sk-mag-a";
            const key = ws === "ws-b" ? "ton_dk_mag_b" : "ton_dk_mag_a";
            return route.fulfill({
              status: 201,
              json: { id, key, access: "personal", expiresAt: "2099-01-01T00:00:00Z", serverUrl: "https://ton.example" },
            });
          }
          if (url.pathname === "/api/devices/setup-keys/sk-mag-a") {
            statusACalls += 1;
            return route.fulfill({ json: statusA });
          }
          if (url.pathname === "/api/devices/setup-keys/sk-mag-b") {
            return route.fulfill({ json: { id: "sk-mag-b", status: "pending", expiresAt: "2099-01-01T00:00:00Z" } });
          }
          if (url.pathname.endsWith("/facts")) return route.fulfill({ json: facts });
          return route.fulfill({ json: {} });
        });

        await page.goto("https://fixture.invalid/?mode=magpie");
        await page.addStyleTag({ content: '[data-slot="magpie-guide"]{position:fixed;top:0;left:0;width:480px;height:680px;overflow:auto}[data-base-ui-inert]{pointer-events:none}' });
        await page.getByRole("tab", { name: "Command line" }).click();
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_mag_a" }).waitFor();

        // M4: an unrelated device arrives AND a positive gateway refresh reports magpieReachable=true
        // while sk-mag-a is STILL pending. Magpie must keep the CLI command & watcher mounted and
        // must NOT advance to "found" / Unrelated Mac!
        devicesByWs["ws-a"] = [unrelated];
        gatewayByWs["ws-a"] = { connected: true, magpieReachable: true };
        await page.evaluate(() => {
          window.dispatchEvent(new Event("fixture:refresh-devices"));
          window.dispatchEvent(new Event("fixture:refresh-gateway"));
        });
        await page.waitForTimeout(400);
        await page.locator('[data-slot="pairing-waiting"]').filter({ hasText: "Waiting for your device…" }).waitFor();
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_mag_a" }).waitFor();
        expect(await page.locator('[data-slot="magpie-guide"]').textContent()).not.toContain("Unrelated Mac");
        expect(await page.locator('[data-slot="magpie-guide"]').textContent()).not.toContain("Pick a model");

        const callsBeforeResolve = statusACalls;
        // Resolve ws-a's key to already-registered Studio Mac; polling must still be live and deliver it!
        devicesByWs["ws-a"] = [unrelated, studio];
        statusA = {
          id: "sk-mag-a",
          status: "already_paired",
          alreadyPaired: true,
          nodeId: studio.nodeId,
          device: studio,
          expiresAt: "2099-01-01T00:00:00Z",
        };
        // L2: Magpie selects Studio Mac (not Unrelated Mac) AND preserves the already-connected ack in Step 1.
        await page
          .locator('[data-slot="magpie-already-paired"]')
          .filter({ hasText: "This computer is already connected as Studio Mac." })
          .waitFor();
        expect(statusACalls).toBeGreaterThan(callsBeforeResolve);
        expect(await page.locator('[data-slot="magpie-guide"]').textContent()).toContain("Device: Studio Mac");
        expect(await page.locator('[data-slot="magpie-guide"]').textContent()).not.toContain("Device: Unrelated Mac");

        // H2: switching to empty ws-b clears ws-a's computer and returns to Step 1 Add a device.
        await page.evaluate(() => window.dispatchEvent(new Event("fixture:switch-b")));
        await page.locator('[data-slot="magpie-guide"]').filter({ hasText: "Add a device" }).waitFor();
        expect(await page.locator('[data-slot="magpie-already-paired"]').count()).toBe(0);
        expect(await page.locator('[data-slot="magpie-guide"]').textContent()).not.toContain("Studio Mac");
        await page.close();
      }

      // ── Scenario 4: H2 workspace switch while ws-a setup-key mint is STILL IN FLIGHT ──
      {
        const page = await browser.newPage();
        page.setDefaultTimeout(8_000);
        let releaseMintA;
        const mintAGate = new Promise((resolveGate) => {
          releaseMintA = resolveGate;
        });
        let mintASeen;
        const mintAStarted = new Promise((resolveSeen) => {
          mintASeen = resolveSeen;
        });

        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          const ws = route.request().headers()["x-workspace-id"] || "ws-a";
          if (url.pathname === "/") {
            return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
          }
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          if (url.pathname === "/api/auth/me") {
            return route.fulfill({
              json: {
                userId: "owner",
                kind: "user",
                role: "owner",
                activeWorkspaceId: ws,
                workspaceId: ws,
                workspaces: [
                  { id: "ws-a", role: "owner" },
                  { id: "ws-b", role: "owner" },
                ],
              },
            });
          }
          if (url.pathname === "/api/desktop/download") return route.fulfill({ json: downloadInfo });
          if (url.pathname === "/api/devices") return route.fulfill({ json: [] });
          if (url.pathname === "/api/devices/setup-keys" && route.request().method() === "POST") {
            if (ws === "ws-a") {
              mintASeen();
              await mintAGate;
              return route.fulfill({
                status: 201,
                json: { id: "sk-late-a", key: "ton_dk_late_a", access: "personal", expiresAt: "2099-01-01T00:00:00Z", serverUrl: "https://ton.example" },
              });
            }
            return route.fulfill({
              status: 201,
              json: { id: "sk-fast-b", key: "ton_dk_fast_b", access: "personal", expiresAt: "2099-01-01T00:00:00Z", serverUrl: "https://ton.example" },
            });
          }
          if (url.pathname.startsWith("/api/devices/setup-keys/")) {
            return route.fulfill({ json: { id: url.pathname.split("/").pop(), status: "pending", expiresAt: "2099-01-01T00:00:00Z" } });
          }
          return route.fulfill({ json: {} });
        });

        await page.goto("https://fixture.invalid/?mode=onboarding");
        await page.locator('[data-slot="onboarding-device-cli"]').click();
        await mintAStarted;

        // Switch to ws-b while ws-a's POST /setup-keys is still pending.
        await page.evaluate(() => window.dispatchEvent(new Event("fixture:switch-b")));
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_fast_b" }).waitFor();

        // Release late ws-a response — it MUST be discarded and never overwrite ws-b's command!
        releaseMintA();
        await page.waitForTimeout(300);
        expect(await page.locator('[data-slot="pair-command"]').textContent()).toContain("ton_dk_fast_b");
        expect(await page.locator('[data-slot="pair-command"]').textContent()).not.toContain("ton_dk_late_a");
        await page.close();
      }

      // ── Scenario 5: M6 terminal expired recovery + M4 renewal polls new key ID ──
      {
        const page = await browser.newPage();
        page.setDefaultTimeout(8_000);
        let mintCount = 0;

        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          if (url.pathname === "/") {
            return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
          }
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          if (url.pathname === "/api/auth/me") {
            return route.fulfill({
              json: { userId: "owner", kind: "user", role: "owner", activeWorkspaceId: "ws-a", workspaceId: "ws-a", workspaces: [{ id: "ws-a", role: "owner" }] },
            });
          }
          if (url.pathname === "/api/desktop/download") return route.fulfill({ json: downloadInfo });
          if (url.pathname === "/api/devices") return route.fulfill({ json: [] });
          if (url.pathname === "/api/devices/setup-keys" && route.request().method() === "POST") {
            mintCount += 1;
            return route.fulfill({
              status: 201,
              json: {
                id: `sk-renew-${mintCount}`,
                key: `ton_dk_renew_${mintCount}`,
                access: "personal",
                expiresAt: "2099-01-01T00:00:00Z",
                serverUrl: "https://ton.example",
              },
            });
          }
          if (url.pathname === "/api/devices/setup-keys/sk-renew-1") {
            return route.fulfill({ json: { id: "sk-renew-1", status: "expired", expiresAt: "2020-01-01T00:00:00Z" } });
          }
          if (url.pathname === "/api/devices/setup-keys/sk-renew-2") {
            return route.fulfill({
              json: {
                id: "sk-renew-2",
                status: "paired",
                alreadyPaired: false,
                nodeId: studio.nodeId,
                device: studio,
                expiresAt: "2099-01-01T00:00:00Z",
              },
            });
          }
          if (url.pathname.endsWith("/facts")) return route.fulfill({ json: facts });
          return route.fulfill({ json: {} });
        });

        await page.goto("https://fixture.invalid/?mode=dialog");
        await page.addStyleTag({ content: '[data-slot="add-device-dialog"]{position:fixed;top:0;left:0;width:500px;height:600px;overflow:auto}[data-base-ui-inert]{pointer-events:none}' });
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_renew_1" }).waitFor();
        await page.locator('[data-slot="pairing-waiting"]').filter({ hasText: "This setup key expired." }).waitFor();
        await page.getByRole("button", { name: "New command" }).click();
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_renew_2" }).waitFor();
        await page.locator('[data-slot="pairing-connected"]').filter({ hasText: "Studio Mac is connected" }).waitFor();
        expect(mintCount).toBe(2);
        await page.close();
      }

      // ── Scenario 6: L3 onboarding wizard footer resets "Continue" -> "Skip for now" on workspace switch ──
      {
        const page = await browser.newPage();
        page.setDefaultTimeout(8_000);
        let devicesByWs = { "ws-a": [studio], "ws-b": [] };

        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          const ws = route.request().headers()["x-workspace-id"] || "ws-a";
          if (url.pathname === "/") {
            return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
          }
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          if (url.pathname === "/api/auth/me") {
            return route.fulfill({
              json: {
                userId: "owner",
                kind: "user",
                role: "owner",
                activeWorkspaceId: ws,
                workspaceId: ws,
                workspaces: [
                  { id: "ws-a", role: "owner" },
                  { id: "ws-b", role: "owner" },
                ],
              },
            });
          }
          if (url.pathname === "/api/desktop/download") return route.fulfill({ json: downloadInfo });
          if (url.pathname === "/api/devices") return route.fulfill({ json: devicesByWs[ws] || [] });
          if (url.pathname === "/api/billing/plans") return route.fulfill({ json: [] });
          if (url.pathname === "/api/auth/providers") return route.fulfill({ json: { providers: [] } });
          if (url.pathname === "/api/billing/account") return route.fulfill({ json: { plan: "free", officialRoutes: false } });
          if (url.pathname === "/api/devices/setup-keys" && route.request().method() === "POST") {
            const id = ws === "ws-b" ? "sk-wiz-b" : "sk-wiz-a";
            const key = ws === "ws-b" ? "ton_dk_wiz_b" : "ton_dk_wiz_a";
            return route.fulfill({
              status: 201,
              json: { id, key, access: "personal", expiresAt: "2099-01-01T00:00:00Z", serverUrl: "https://ton.example" },
            });
          }
          if (url.pathname === "/api/devices/setup-keys/sk-wiz-a") {
            return route.fulfill({
              json: {
                id: "sk-wiz-a",
                status: "already_paired",
                alreadyPaired: true,
                nodeId: studio.nodeId,
                device: studio,
                expiresAt: "2099-01-01T00:00:00Z",
              },
            });
          }
          if (url.pathname === "/api/devices/setup-keys/sk-wiz-b") {
            return route.fulfill({ json: { id: "sk-wiz-b", status: "pending", expiresAt: "2099-01-01T00:00:00Z" } });
          }
          if (url.pathname.endsWith("/facts")) return route.fulfill({ json: facts });
          return route.fulfill({ json: {} });
        });

        await page.goto("https://fixture.invalid/?mode=wizard");
        await page.getByRole("button", { name: "Skip for now" }).waitFor();
        await page.locator('[data-slot="onboarding-device-cli"]').click();
        await page.getByRole("button", { name: "Continue" }).waitFor();

        // L3: in-place switch to ws-b resets the footer label back to "Skip for now".
        await page.evaluate(() => window.dispatchEvent(new Event("fixture:switch-b")));
        await page.getByRole("button", { name: "Skip for now" }).waitFor();
        expect(await page.getByRole("button", { name: "Continue" }).count()).toBe(0);
        await page.close();
      }
    } finally {
      await browser.close();
    }
  },
  180_000,
);
