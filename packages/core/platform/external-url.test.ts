import assert from "node:assert/strict";
import { afterEach, describe, it } from "node:test";
import { safeHttpUrl } from "./external-url";
import { createWebPlatformAdapter } from "./web/platform";

describe("safeHttpUrl", () => {
  it("accepts valid http:// and https:// URLs", () => {
    assert.equal(
      safeHttpUrl("https://github.com/acme/repo/pull/42"),
      "https://github.com/acme/repo/pull/42",
    );
    assert.equal(
      safeHttpUrl("http://127.0.0.1:8618/api/drive/c1/file?v=2#top"),
      "http://127.0.0.1:8618/api/drive/c1/file?v=2#top",
    );
    assert.equal(safeHttpUrl("  HTTPS://Example.COM/pr/9  "), "HTTPS://Example.COM/pr/9");
  });

  it("rejects dangerous schemes, malformed inputs, and control chars", () => {
    const unsafe = [
      "",
      "   ",
      null,
      undefined,
      "javascript:alert(1)",
      "JAVASCRIPT:alert(1)",
      "java\tscript:alert(1)",
      "java\nscript:alert(1)",
      "data:text/html,<script>alert(1)</script>",
      "vbscript:msgbox(1)",
      "file:///etc/passwd",
      "ftp://example.com/file",
      "//evil.example/pr/1",
      "/relative/path",
      "https:example.com/pull/1",
      "http://",
      "https://example.com/pull/1\nSet-Cookie: a=1",
    ];
    for (const input of unsafe) {
      assert.equal(safeHttpUrl(input), null, `expected null for ${String(input)}`);
    }
  });
});

describe("createWebPlatformAdapter.openExternal", () => {
  const g = globalThis as Record<string, unknown>;
  const hadWindow = Object.prototype.hasOwnProperty.call(g, "window");
  const originalWindow = g.window;

  afterEach(() => {
    if (hadWindow) {
      g.window = originalWindow;
    } else {
      delete g.window;
    }
  });

  it("only calls window.open for validated http(s) URLs", () => {
    const opened: Array<[string | URL | undefined, string | undefined, string | undefined]> = [];
    g.window = {
      location: { origin: "https://app.example", host: "app.example", protocol: "https:" },
      open: (url?: string | URL, target?: string, features?: string) => {
        opened.push([url, target, features]);
        return null;
      },
    };

    const adapter = createWebPlatformAdapter();
    adapter.openExternal("javascript:alert(1)");
    adapter.openExternal("data:text/html,<script>alert(1)</script>");
    adapter.openExternal("file:///etc/passwd");
    adapter.openExternal("https:evil.com");
    assert.deepEqual(opened, []);

    adapter.openExternal("https://github.com/acme/repo/pull/99");
    assert.deepEqual(opened, [
      ["https://github.com/acme/repo/pull/99", "_blank", "noopener,noreferrer"],
    ]);
  });
});
