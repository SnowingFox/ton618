import assert from "node:assert/strict";
import { afterEach, describe, it } from "node:test";
import {
  mkdtempSync,
  readFileSync,
  rmSync,
  statSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import type { DaemonStatus } from "../shared/ipc-types";
import {
  AuthManager,
  type DaemonControllerLike,
  type SafeStorageLike,
} from "./auth-manager";

function createFakeSafeStorage(available = true): SafeStorageLike {
  return {
    isEncryptionAvailable: () => available,
    encryptString: (plainText: string) =>
      Buffer.from(`sealed:${plainText}`, "utf8"),
    decryptString: (encrypted: Buffer) => {
      const s = encrypted.toString("utf8");
      if (!s.startsWith("sealed:")) {
        throw new Error("bad ciphertext");
      }
      return s.slice("sealed:".length);
    },
  };
}

function createFakeDaemon(): {
  daemon: DaemonControllerLike;
  connectCalls: Array<{
    wsUrl: string;
    nodeToken: string;
    options?: { nodeId?: string; workspaceId?: string; canAdopt?: (nodeId: string) => Promise<boolean> };
  }>;
  stopCount: () => number;
} {
  let status: DaemonStatus = { running: false, connected: false };
  let stops = 0;
  const connectCalls: Array<{
    wsUrl: string;
    nodeToken: string;
    options?: { nodeId?: string; workspaceId?: string; canAdopt?: (nodeId: string) => Promise<boolean> };
  }> = [];

  return {
    daemon: {
      getStatus: () => ({ ...status }),
      connectRemote: async (wsUrl, nodeToken, options) => {
        connectCalls.push({ wsUrl, nodeToken, options });
        status = {
          running: true,
          connected: true,
          nodeId: options?.nodeId ?? "device-1",
          serverWsUrl: wsUrl,
        };
        return { ...status };
      },
      stop: async () => {
        stops += 1;
        status = { running: false, connected: false };
        return { ...status };
      },
    },
    connectCalls,
    stopCount: () => stops,
  };
}

describe("AuthManager", () => {
  const dirs: string[] = [];

  function makeTempDir(): string {
    const dir = mkdtempSync(join(tmpdir(), "ton618-auth-mgr-"));
    dirs.push(dir);
    return dir;
  }

  afterEach(() => {
    for (const dir of dirs.splice(0)) {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("persists a stable fingerprint with 0600 permissions and resolves active URLs", async () => {
    const dir = makeTempDir();
    const { daemon } = createFakeDaemon();
    const mgr1 = new AuthManager({
      userDataDir: dir,
      daemonManager: daemon,
      safeStorage: createFakeSafeStorage(),
      openExternal: async () => {},
    });

    const fp1 = mgr1.getFingerprint();
    assert.match(fp1, /^[0-9a-f]{32}$/);
    assert.equal(mgr1.activeApiBaseUrl("http://127.0.0.1:8618"), "http://127.0.0.1:8618");

    const filePath = join(dir, "connection.json");
    if (process.platform !== "win32") {
      assert.equal(statSync(filePath).mode & 0o777, 0o600);
    }

    await mgr1.setConnection({
      mode: "remote",
      remoteUrl: "https://ton618.ai-skills.sh/",
    });
    assert.equal(
      mgr1.activeApiBaseUrl("http://127.0.0.1:8618"),
      "https://ton618.ai-skills.sh",
    );
    assert.equal(
      mgr1.isRemoteServerRequest("https://ton618.ai-skills.sh/api/auth/me"),
      true,
    );
    assert.equal(
      mgr1.isRemoteServerRequest("http://ton618.ai-skills.sh/api/auth/me"),
      false,
    );
    assert.equal(
      mgr1.isRemoteServerRequest("http://127.0.0.1:8618/api/auth/me"),
      false,
    );

    const mgr2 = new AuthManager({
      userDataDir: dir,
      daemonManager: daemon,
      safeStorage: createFakeSafeStorage(),
      openExternal: async () => {},
    });
    assert.equal(mgr2.getFingerprint(), fp1);
    assert.equal(mgr2.getMode(), "remote");
  });

  it("keeps pending nonce on mismatch, exchanges valid deep link, encrypts tokens, and enrolls relay", async () => {
    const dir = makeTempDir();
    const { daemon, connectCalls, stopCount } = createFakeDaemon();
    const openedUrls: string[] = [];
    const requests: Array<{ url: string; auth: string | null; body: unknown }> = [];
    let authChangedCount = 0;

    const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const auth = new Headers(init?.headers).get("Authorization");
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      requests.push({ url, auth, body });

      if (url.endsWith("/api/auth/desktop/exchange")) {
        return new Response(
          JSON.stringify({
            sessionToken: "ton_ss_secret_session",
            user: { id: "user-42" },
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/api/devices/enroll")) {
        return new Response(
          JSON.stringify({
            nodeId: "device-abc",
            nodeToken: "ton_nt_secret_node",
            wsUrl: "wss://ton618.ai-skills.sh/ws/nodes",
            workspaceId: "ws-1",
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/api/auth/logout")) {
        return new Response(JSON.stringify({ ok: true, revoked: true }), { status: 200 });
      }
      return new Response("not found", { status: 404 });
    }) as typeof globalThis.fetch;

    const mgr = new AuthManager({
      userDataDir: dir,
      daemonManager: daemon,
      safeStorage: createFakeSafeStorage(true),
      openExternal: async (u) => {
        openedUrls.push(u);
      },
      fetchImpl: fakeFetch,
    });
    mgr.on("auth-changed", () => {
      authChangedCount += 1;
    });

    await mgr.startBrowserSignIn();
    assert.equal(openedUrls.length, 1);
    const opened = new URL(openedUrls[0]!);
    assert.equal(opened.origin, "https://ton618.ai-skills.sh");
    assert.equal(opened.pathname, "/signin");
    const nonce = opened.searchParams.get("desktop_nonce");
    assert.ok(nonce && /^[0-9a-f]{48}$/.test(nonce));

    // Malformed callbacks are refused before any network call (TON-115).
    const requestsBefore = requests.length;
    for (const junk of [
      `ton618://auth/callback?code=goodcode&nonce=${nonce}&next=https://evil.example`,
      `ton618://auth/callback?code=good%20code&nonce=${nonce}`,
      `ton618://auth/callback?code=goodcode&nonce=${nonce}#x`,
    ]) {
      const res = await mgr.handleDeepLink(junk);
      assert.equal(res.ok, false, junk);
    }
    assert.equal(requests.length, requestsBefore);

    // Wrong nonce must fail WITHOUT wiping pending nonce.
    const bad = await mgr.handleDeepLink(
      `ton618://auth/callback?code=abcdefgh&nonce=${"0".repeat(48)}`,
    );
    assert.equal(bad.handled, true);
    assert.equal(bad.ok, false);
    assert.equal(mgr.isSignedIn(), false);

    // Valid deep link succeeds right after the rejected mismatch.
    const good = await mgr.handleDeepLink(
      `ton618://auth/callback?code=goodcode&nonce=${nonce}`,
    );
    assert.equal(good.handled, true);
    assert.equal(good.ok, true);
    assert.equal(mgr.isSignedIn(), true);
    assert.equal(mgr.getSessionToken(), "ton_ss_secret_session");
    assert.equal(authChangedCount, 1);

    // TON-143 / audit R3: signing in never adds this computer by itself; the app asks once.
    assert.equal(mgr.getNodeToken(), undefined);
    assert.equal(connectCalls.length, 0);
    assert.equal(requests.some((r) => r.url.endsWith("/api/devices/enroll")), false);
    assert.equal(mgr.getConnection().enrollPending, true);

    // "Add this Mac" adds it and stops asking.
    const enrolled = await mgr.enrollRelay();
    assert.deepEqual(enrolled, { ok: true, nodeId: "device-abc" });
    assert.equal(mgr.getConnection().enrollPending, undefined);
    assert.equal(mgr.getNodeToken(), "ton_nt_secret_node");
    assert.equal(authChangedCount, 2);
    assert.equal(connectCalls.length, 1);
    assert.equal(connectCalls[0]?.wsUrl, "wss://ton618.ai-skills.sh/ws/nodes");
    assert.equal(connectCalls[0]?.nodeToken, "ton_nt_secret_node");
    assert.equal(connectCalls[0]?.options?.nodeId, "device-abc");

    // Tokens on disk are encrypted via safeStorage, not stored in plaintext.
    const rawOnDisk = readFileSync(join(dir, "connection.json"), "utf8");
    assert.equal(rawOnDisk.includes("ton_ss_secret_session"), false);
    assert.equal(rawOnDisk.includes("ton_nt_secret_node"), false);

    // Sign out revokes remote session, clears tokens, stops daemon, and notifies.
    const result = await mgr.signOut();
    assert.deepEqual(result, { revoked: true });
    assert.equal(mgr.isSignedIn(), false);
    assert.equal(mgr.getSessionToken(), undefined);
    assert.equal(mgr.getNodeToken(), undefined);
    assert.equal(stopCount(), 1);
    assert.equal(authChangedCount, 3);
    assert.equal(
      requests.some(
        (r) =>
          r.url === "https://ton618.ai-skills.sh/api/auth/logout" &&
          r.auth === "Bearer ton_ss_secret_session",
      ),
      true,
    );
  });
  it("reports sign-out honestly when the server does not confirm the session ended (TON-118)", async () => {
    const cases: Array<{ name: string; respond: () => Response | Promise<Response>; want: boolean; error?: RegExp }> = [
      { name: "revoked", respond: () => new Response(JSON.stringify({ ok: true, revoked: true }), { status: 200 }), want: true },
      // An older server answered 200 without revoking a bearer session.
      { name: "old server", respond: () => new Response(JSON.stringify({ ok: true }), { status: 200 }), want: false, error: /did not confirm/ },
      { name: "server error", respond: () => new Response("{}", { status: 503 }), want: false, error: /503/ },
      { name: "offline", respond: () => Promise.reject(new TypeError("fetch failed")), want: false, error: /could not be reached/ },
    ];
    for (const c of cases) {
      const dir = makeTempDir();
      const { daemon } = createFakeDaemon();
      const fakeFetch = (async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/auth/desktop/exchange")) {
          return new Response(JSON.stringify({ sessionToken: "ton_ss_s", user: { id: "u" } }), { status: 200 });
        }
        if (url.endsWith("/api/devices/enroll")) {
          return new Response(JSON.stringify({ nodeId: "d", nodeToken: "ton_nt_n", wsUrl: "wss://x/ws/nodes" }), { status: 200 });
        }
        if (url.endsWith("/api/auth/logout")) return c.respond();
        return new Response("not found", { status: 404 });
      }) as typeof globalThis.fetch;
      const opened: string[] = [];
      const mgr = new AuthManager({
        userDataDir: dir,
        daemonManager: daemon,
        safeStorage: createFakeSafeStorage(true),
        openExternal: async (u) => {
          opened.push(u);
        },
        fetchImpl: fakeFetch,
      });
      await mgr.startBrowserSignIn();
      const nonce = new URL(opened[0]!).searchParams.get("desktop_nonce");
      await mgr.handleDeepLink(`ton618://auth/callback?code=code1234&nonce=${nonce}`);
      assert.equal(mgr.isSignedIn(), true, c.name);

      const res = await mgr.signOut();
      assert.equal(res.revoked, c.want, c.name);
      if (c.error) assert.match(res.error ?? "", c.error, c.name);
      else assert.equal(res.error, undefined, c.name);
      // Local credentials are cleared either way.
      assert.equal(mgr.isSignedIn(), false, c.name);
      assert.equal(mgr.getSessionToken(), undefined, c.name);
    }
  });
});

describe("AuthManager device enrollment (TON-143)", () => {
  it("adopts the CLI service for this server instead of enrolling a second device", async () => {
    const dir = mkdtempSync(join(tmpdir(), "ton618-auth-adopt-"));
    try {
      const { daemon, connectCalls } = createFakeDaemon();
      const adoptCalls: string[] = [];
      const adoptable: boolean[] = [];
      daemon.adoptExisting = async (wsUrl, canAdopt) => {
        adoptCalls.push(wsUrl);
        // The CLI paired this computer as someone else's device first, then as the user's own.
        adoptable.push(Boolean(await canAdopt?.("device-of-someone-else")));
        return (await canAdopt?.("device-from-cli")) ? { nodeId: "device-from-cli" } : null;
      };
      const enrollRequests: string[] = [];
      const fakeFetch = (async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/auth/desktop/exchange")) {
          return new Response(JSON.stringify({ sessionToken: "ton_ss_s", user: { id: "u1" } }), { status: 200 });
        }
        if (url.endsWith("/api/devices")) {
          // Personal devices of other people are not listed to the caller (server rule).
          return new Response(
            JSON.stringify([{ nodeId: "device-from-cli", ownerUserId: "u1", access: "personal" }]),
            { status: 200 },
          );
        }
        if (url.endsWith("/api/devices/enroll")) enrollRequests.push(url);
        return new Response("not found", { status: 404 });
      }) as typeof globalThis.fetch;
      const opened: string[] = [];
      const mgr = new AuthManager({
        userDataDir: dir,
        daemonManager: daemon,
        safeStorage: createFakeSafeStorage(true),
        openExternal: async (u) => {
          opened.push(u);
        },
        fetchImpl: fakeFetch,
      });
      await mgr.startBrowserSignIn();
      const nonce = new URL(opened[0]!).searchParams.get("desktop_nonce");
      const res = await mgr.handleDeepLink(`ton618://auth/callback?code=goodcode&nonce=${nonce}`);
      assert.equal(res.ok, true);
      assert.deepEqual(adoptCalls, ["wss://ton618.ai-skills.sh/ws/nodes"]);
      assert.deepEqual(adoptable, [false]);
      assert.equal(enrollRequests.length, 0);
      assert.equal(connectCalls.length, 0);
      const conn = mgr.getConnection();
      assert.equal(conn.nodeId, "device-from-cli");
      assert.equal(conn.enrollPending, undefined);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("declining stops asking, and sign-out removes the desktop's service", async () => {
    const dir = mkdtempSync(join(tmpdir(), "ton618-auth-decline-"));
    try {
      const { daemon } = createFakeDaemon();
      let removed = 0;
      daemon.removeService = async () => {
        removed += 1;
      };
      const fakeFetch = (async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/auth/desktop/exchange")) {
          return new Response(JSON.stringify({ sessionToken: "ton_ss_s", user: { id: "u1" } }), { status: 200 });
        }
        if (url.endsWith("/api/auth/logout")) {
          return new Response(JSON.stringify({ revoked: true }), { status: 200 });
        }
        return new Response("not found", { status: 404 });
      }) as typeof globalThis.fetch;
      const opened: string[] = [];
      const mgr = new AuthManager({
        userDataDir: dir,
        daemonManager: daemon,
        safeStorage: createFakeSafeStorage(true),
        openExternal: async (u) => {
          opened.push(u);
        },
        fetchImpl: fakeFetch,
      });
      await mgr.startBrowserSignIn();
      const nonce = new URL(opened[0]!).searchParams.get("desktop_nonce");
      await mgr.handleDeepLink(`ton618://auth/callback?code=goodcode&nonce=${nonce}`);
      assert.equal(mgr.getConnection().enrollPending, true);
      mgr.declineEnroll();
      assert.equal(mgr.getConnection().enrollPending, undefined);

      // The answer survives a restart.
      const again = new AuthManager({
        userDataDir: dir,
        daemonManager: daemon,
        safeStorage: createFakeSafeStorage(true),
        fetchImpl: fakeFetch,
      });
      assert.equal(again.getConnection().enrollPending, undefined);

      await again.signOut();
      assert.equal(removed, 1);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("passes canAdopt into connectRemote on enrollRelay and startSavedRelayOrEnroll (TON-308)", async () => {
    const dir = mkdtempSync(join(tmpdir(), "ton618-auth-can-adopt-"));
    try {
      const { daemon, connectCalls } = createFakeDaemon();
      daemon.adoptExisting = async () => null;
      const fakeFetch = (async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/auth/desktop/exchange")) {
          return new Response(
            JSON.stringify({ sessionToken: "ton_ss_bob", user: { id: "u-bob" } }),
            { status: 200 },
          );
        }
        if (url.endsWith("/api/devices/enroll")) {
          return new Response(
            JSON.stringify({
              nodeId: "node-bob",
              nodeToken: "ton_nt_bob",
              wsUrl: "wss://ton618.ai-skills.sh/ws/nodes",
            }),
            { status: 200 },
          );
        }
        if (url.endsWith("/api/devices")) {
          return new Response(
            JSON.stringify([
              { nodeId: "node-bob-cli", ownerUserId: "u-bob", access: "personal" },
              { nodeId: "node-shared", ownerUserId: "u-admin", access: "shared" },
              { nodeId: "node-alice-leaked", ownerUserId: "u-alice", access: "personal" },
            ]),
            { status: 200 },
          );
        }
        return new Response("not found", { status: 404 });
      }) as typeof globalThis.fetch;

      const opened: string[] = [];
      const mgr = new AuthManager({
        userDataDir: dir,
        daemonManager: daemon,
        safeStorage: createFakeSafeStorage(true),
        openExternal: async (u) => {
          opened.push(u);
        },
        fetchImpl: fakeFetch,
      });
      await mgr.startBrowserSignIn();
      const nonce = new URL(opened[0]!).searchParams.get("desktop_nonce");
      await mgr.handleDeepLink(`ton618://auth/callback?code=goodcode&nonce=${nonce}`);

      const enrolled = await mgr.enrollRelay();
      assert.equal(enrolled.ok, true);
      assert.equal(connectCalls.length, 1);
      const enrollCanAdopt = connectCalls[0]!.options?.canAdopt;
      assert.equal(typeof enrollCanAdopt, "function");
      assert.equal(await enrollCanAdopt!("node-bob-cli"), true);
      assert.equal(await enrollCanAdopt!("node-shared"), true);
      assert.equal(await enrollCanAdopt!("node-alice-leaked"), false);
      assert.equal(await enrollCanAdopt!("node-unknown"), false);

      // Saved relay reconnect also passes canAdopt into connectRemote.
      await mgr.startSavedRelayOrEnroll();
      assert.equal(connectCalls.length, 2);
      const savedCanAdopt = connectCalls[1]!.options?.canAdopt;
      assert.equal(typeof savedCanAdopt, "function");
      assert.equal(await savedCanAdopt!("node-alice-leaked"), false);
      assert.equal(await savedCanAdopt!("node-bob-cli"), true);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("matches custom profile protocol and rejects mismatched or null protocol OS deep links", async () => {
    const dir = mkdtempSync(join(tmpdir(), "ton618-auth-proto-"));
    try {
      const { daemon } = createFakeDaemon();
      const exchanged: string[] = [];
      const fakeFetch = (async (input: string | URL | Request, init?: RequestInit) => {
        const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
        if (url.endsWith("/api/auth/desktop/exchange") && init?.method === "POST") {
          exchanged.push(String(init.body ?? ""));
          return new Response(
            JSON.stringify({ sessionToken: "ton_ss_custom_proto", user: { id: "u-custom" } }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        return new Response("not found", { status: 404 });
      }) as typeof globalThis.fetch;

      const opened: string[] = [];
      const customMgr = new AuthManager({
        userDataDir: dir,
        daemonManager: daemon,
        safeStorage: createFakeSafeStorage(true),
        protocol: "ton618-custom",
        openExternal: async (u) => {
          opened.push(u);
        },
        fetchImpl: fakeFetch,
      });

      await customMgr.startBrowserSignIn();
      const nonce = new URL(opened[0]!).searchParams.get("desktop_nonce")!;

      // Default ton618:// scheme is ignored by a custom-protocol build.
      const wrong = await customMgr.handleDeepLink(`ton618://auth/callback?code=goodcode&nonce=${nonce}`);
      assert.deepEqual(wrong, { handled: false, ok: false });
      assert.equal(exchanged.length, 0);

      // Matching custom scheme succeeds.
      const right = await customMgr.handleDeepLink(`ton618-custom://auth/callback?code=goodcode&nonce=${nonce}`);
      assert.equal(right.handled, true);
      assert.equal(right.ok, true);
      assert.equal(customMgr.isSignedIn(), true);
      assert.equal(exchanged.length, 1);

      // Null-protocol build rejects all OS deep links (including ton618://), while in-app sign-in works.
      const nullDir = mkdtempSync(join(tmpdir(), "ton618-auth-null-proto-"));
      try {
        const nullMgr = new AuthManager({
          userDataDir: nullDir,
          daemonManager: daemon,
          safeStorage: createFakeSafeStorage(true),
          protocol: null,
          fetchImpl: fakeFetch,
        });
        const inAppNonce = nullMgr.beginInAppSignIn();
        assert.deepEqual(
          await nullMgr.handleDeepLink(`ton618://auth/callback?code=goodcode&nonce=${inAppNonce}`),
          { handled: false, ok: false },
        );
        assert.deepEqual(
          await nullMgr.handleDeepLink(`ton618-custom://auth/callback?code=goodcode&nonce=${inAppNonce}`),
          { handled: false, ok: false },
        );
        assert.equal(exchanged.length, 1);

        // Dangerous schemes are rejected even in-app.
        const badInApp = await nullMgr.completeInAppSignIn(`javascript://auth/callback?code=goodcode&nonce=${inAppNonce}`);
        assert.equal(badInApp.ok, false);
        assert.equal(exchanged.length, 1);

        // Safe custom scheme completes in-app sign-in on a null-protocol build.
        const okInApp = await nullMgr.completeInAppSignIn(`ton618-custom://auth/callback?code=goodcode&nonce=${inAppNonce}`);
        assert.equal(okInApp.ok, true);
        assert.equal(nullMgr.isSignedIn(), true);
      } finally {
        rmSync(nullDir, { recursive: true, force: true });
      }
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});
