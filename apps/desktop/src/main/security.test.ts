import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  buildAppCsp,
  connectSourcesFor,
  findDeepLinkArg,
  isAppRendererUrl,
  isSameServer,
  isTrustedAppFrame,
  parseGalaxiaDeepLink,
  isGalaxiaDeepLink,
  DEEP_LINK_SCHEMES,
  deepLinkSchemesFor,
  type IpcEventLike,
} from "./security";

const FILE_ENTRY = { url: "file:///Applications/TON%20618.app/Contents/Resources/app.asar/out/renderer/index.html" };
const DEV_ENTRY = { url: "http://localhost:5179/" };

function directive(csp: string, name: string): string[] {
  const part = csp.split(";").map((s) => s.trim()).find((s) => s.startsWith(`${name} `));
  return part ? part.split(/\s+/).slice(1) : [];
}

describe("buildAppCsp", () => {
  it("allows only app scripts and the configured servers", () => {
    const csp = buildAppCsp({ apiBaseUrls: ["http://127.0.0.1:8618", "https://ton618.ai-skills.sh"] });
    assert.deepEqual(directive(csp, "script-src"), ["'self'"]);
    assert.deepEqual(directive(csp, "object-src"), ["'none'"]);
    assert.deepEqual(directive(csp, "base-uri"), ["'none'"]);
    assert.deepEqual(directive(csp, "frame-ancestors"), ["'none'"]);
    assert.deepEqual(directive(csp, "form-action"), ["'none'"]);
    assert.deepEqual(directive(csp, "frame-src"), ["'none'"]);
    assert.deepEqual(directive(csp, "connect-src"), [
      "'self'",
      "http://127.0.0.1:8618",
      "ws://127.0.0.1:8618",
      "https://ton618.ai-skills.sh",
      "wss://ton618.ai-skills.sh",
    ]);
    assert.ok(!csp.includes("unsafe-eval"));
    assert.ok(!directive(csp, "script-src").includes("'unsafe-inline'"));
    // No wildcard network access.
    assert.ok(!directive(csp, "connect-src").some((v) => v === "https:" || v === "*" || v === "wss:"));
  });

  it("adds the Vite dev server only in dev", () => {
    const csp = buildAppCsp({ apiBaseUrls: ["http://127.0.0.1:8618"], devServerUrl: "http://localhost:5179/" });
    assert.ok(directive(csp, "connect-src").includes("ws://localhost:5179"));
    assert.ok(directive(csp, "script-src").includes("http://localhost:5179"));
    assert.ok(directive(csp, "script-src").includes("'unsafe-inline'"), "Fast Refresh preamble in dev only");
  });

  it("lets attachment images load from the server", () => {
    const csp = buildAppCsp({ apiBaseUrls: ["http://127.0.0.1:8618"] });
    assert.ok(directive(csp, "img-src").includes("http://127.0.0.1:8618"));
    assert.ok(!directive(csp, "img-src").includes("ws://127.0.0.1:8618"));
  });

  it("ignores non-http server URLs", () => {
    assert.deepEqual(connectSourcesFor(["javascript:alert(1)", "file:///etc/passwd", "not a url"]), []);
  });
});

describe("isAppRendererUrl", () => {
  it("matches only the renderer file in packaged builds", () => {
    assert.equal(isAppRendererUrl(FILE_ENTRY.url, FILE_ENTRY), true);
    assert.equal(isAppRendererUrl(`${FILE_ENTRY.url}#/threads`, FILE_ENTRY), true);
    assert.equal(isAppRendererUrl("file:///tmp/evil.html", FILE_ENTRY), false);
    assert.equal(isAppRendererUrl("https://example.com/", FILE_ENTRY), false);
    assert.equal(isAppRendererUrl("data:text/html,hi", FILE_ENTRY), false);
    assert.equal(isAppRendererUrl("", FILE_ENTRY), false);
  });

  it("matches the dev server origin in dev", () => {
    assert.equal(isAppRendererUrl("http://localhost:5179/index.html", DEV_ENTRY), true);
    assert.equal(isAppRendererUrl("http://localhost:5180/", DEV_ENTRY), false);
  });
});

describe("isTrustedAppFrame", () => {
  const ids = new Set([1]);
  const event = (over: Partial<IpcEventLike> & { url?: string; parent?: unknown; id?: number }): IpcEventLike => ({
    sender: { id: over.id ?? 1, isDestroyed: () => false },
    senderFrame: over.senderFrame === undefined ? { url: over.url ?? FILE_ENTRY.url, parent: over.parent ?? null } : over.senderFrame,
  });

  it("accepts the app window's main frame", () => {
    assert.equal(isTrustedAppFrame(event({}), ids, FILE_ENTRY), true);
  });

  it("refuses browser tabs, subframes, navigated documents and missing frames", () => {
    assert.equal(isTrustedAppFrame(event({ id: 2 }), ids, FILE_ENTRY), false, "other webContents (browser tab)");
    assert.equal(isTrustedAppFrame(event({ parent: {} }), ids, FILE_ENTRY), false, "subframe");
    assert.equal(isTrustedAppFrame(event({ url: "https://evil.example/" }), ids, FILE_ENTRY), false, "navigated away");
    assert.equal(isTrustedAppFrame(event({ senderFrame: null }), ids, FILE_ENTRY), false, "no frame");
    assert.equal(
      isTrustedAppFrame({ sender: { id: 1, isDestroyed: () => true }, senderFrame: { url: FILE_ENTRY.url, parent: null } }, ids, FILE_ENTRY),
      false,
      "destroyed sender",
    );
  });
});

describe("parseGalaxiaDeepLink", () => {
  const code = "a".repeat(48);
  const nonce = "b".repeat(48);

  it("accepts the auth callback", () => {
    assert.deepEqual(parseGalaxiaDeepLink(`galaxia://auth/callback?code=${code}&nonce=${nonce}`), {
      kind: "auth-callback",
      code,
      nonce,
    });
    assert.ok(parseGalaxiaDeepLink(`galaxia://auth/callback/?nonce=${nonce}&code=${code}`));
  });

  it("rejects anything else", () => {
    const bad = [
      undefined,
      42,
      "",
      `https://auth/callback?code=${code}&nonce=${nonce}`,
      `galaxia://evil/callback?code=${code}&nonce=${nonce}`,
      `galaxia://auth/other?code=${code}&nonce=${nonce}`,
      `galaxia://auth/callback/x?code=${code}&nonce=${nonce}`,
      `galaxia://user:pw@auth/callback?code=${code}&nonce=${nonce}`,
      `galaxia://auth:99/callback?code=${code}&nonce=${nonce}`,
      `galaxia://auth/callback?code=${code}&nonce=${nonce}#frag`,
      `galaxia://auth/callback?code=${code}`,
      `galaxia://auth/callback?code=${code}&nonce=${nonce}&next=https://evil`,
      `galaxia://auth/callback?code=${code}&code=${code}&nonce=${nonce}`,
      `galaxia://auth/callback?code=${code}&nonce=<script>`,
      `galaxia://auth/callback?code=short&nonce=${nonce}`,
      `galaxia://auth/callback?code=${code}&nonce=${nonce}\n`,
      `galaxia://auth/callback?code=${"c".repeat(3000)}&nonce=${nonce}`,
    ];
    for (const input of bad) {
      assert.equal(parseGalaxiaDeepLink(input), null, String(input).slice(0, 80));
    }
  });
});

describe("findDeepLinkArg", () => {
  it("finds a galaxia:// argument", () => {
    assert.equal(findDeepLinkArg(["/usr/bin/app", "--flag", "galaxia://auth/callback?x"]), "galaxia://auth/callback?x");
    assert.equal(findDeepLinkArg(["/usr/bin/app", "https://x"]), null);
  });

  it("finds a pre-rename ton618:// argument too (TON-187)", () => {
    assert.equal(findDeepLinkArg(["/usr/bin/app", "ton618://auth/callback?x"]), "ton618://auth/callback?x");
  });
});

describe("legacy ton618:// deep links (TON-187)", () => {
  const code = "a".repeat(48);
  const nonce = "b".repeat(48);

  it("parses a ton618:// auth callback like a galaxia:// one", () => {
    assert.deepEqual(parseGalaxiaDeepLink(`ton618://auth/callback?code=${code}&nonce=${nonce}`), {
      kind: "auth-callback",
      code,
      nonce,
    });
    assert.deepEqual(parseGalaxiaDeepLink(`TON618://auth/callback/?nonce=${nonce}&code=${code}`), {
      kind: "auth-callback",
      code,
      nonce,
    });
  });

  it("applies the same strict checks to ton618:// links", () => {
    for (const input of [
      `ton618://evil/callback?code=${code}&nonce=${nonce}`,
      `ton618://auth/other?code=${code}&nonce=${nonce}`,
      `ton618://user:pw@auth/callback?code=${code}&nonce=${nonce}`,
      `ton618://auth/callback?code=${code}`,
      `ton618://auth/callback?code=${code}&nonce=${nonce}&next=https://evil`,
    ]) {
      assert.equal(parseGalaxiaDeepLink(input), null, input);
    }
  });

  it("registers both schemes for the public galaxia profile, none for a scheme-less profile", () => {
    assert.deepEqual(deepLinkSchemesFor("galaxia"), ["galaxia", "ton618"]);
    assert.deepEqual(deepLinkSchemesFor(null), []);
    assert.deepEqual(deepLinkSchemesFor(""), []);
    assert.deepEqual(deepLinkSchemesFor("acme"), ["acme"]);
  });

  it("registers both schemes", () => {
    assert.deepEqual([...DEEP_LINK_SCHEMES], ["galaxia", "ton618"]);
    assert.equal(isGalaxiaDeepLink("galaxia://auth/callback"), true);
    assert.equal(isGalaxiaDeepLink("ton618://auth/callback"), true);
    assert.equal(isGalaxiaDeepLink("https://example.com"), false);
  });
});

describe("isSameServer", () => {
  const allowed = ["ws://127.0.0.1:8618", "wss://ton618.ai-skills.sh"];
  it("matches the same host and port across http/ws forms", () => {
    assert.equal(isSameServer("http://127.0.0.1:8618", allowed), true);
    assert.equal(isSameServer("ws://127.0.0.1:8618/ws/nodes", allowed), true);
    assert.equal(isSameServer("https://ton618.ai-skills.sh", allowed), true);
  });
  it("rejects other servers, downgrades and junk", () => {
    assert.equal(isSameServer("ws://127.0.0.1:9999", allowed), false);
    assert.equal(isSameServer("ws://ton618.ai-skills.sh", allowed), false, "plaintext to a TLS server");
    assert.equal(isSameServer("wss://evil.example", allowed), false);
    assert.equal(isSameServer("file:///etc/passwd", allowed), false);
    assert.equal(isSameServer("not a url", allowed), false);
  });
});
