import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { browserHostUrl, nextBackoff } from "./host-bridge";
import { isAllowedUrl, normalizeBrowserUrl } from "./url";

describe("normalizeBrowserUrl", () => {
  it("adds schemes and searches free text", () => {
    assert.equal(normalizeBrowserUrl(""), "about:blank");
    assert.equal(normalizeBrowserUrl(undefined), "about:blank");
    assert.equal(normalizeBrowserUrl("example.com"), "https://example.com/");
    assert.equal(normalizeBrowserUrl("docs.rs/serde"), "https://docs.rs/serde");
    assert.equal(normalizeBrowserUrl("localhost:3000/app"), "http://localhost:3000/app");
    assert.equal(normalizeBrowserUrl("127.0.0.1:8618"), "http://127.0.0.1:8618/");
    assert.equal(normalizeBrowserUrl("localhost"), "http://localhost/");
    assert.equal(normalizeBrowserUrl("https://example.com/x?y=1"), "https://example.com/x?y=1");
    assert.equal(normalizeBrowserUrl("how to center a div"), "https://duckduckgo.com/?q=how%20to%20center%20a%20div");
    assert.equal(normalizeBrowserUrl("about:blank"), "about:blank");
  });

  it("refuses local files and browser internals unless allowed", () => {
    assert.throws(() => normalizeBrowserUrl("file:///etc/passwd"), /file:\/\/ URLs are disabled/);
    assert.equal(normalizeBrowserUrl("file:///tmp/a.html", { allowFile: true }), "file:///tmp/a.html");
    assert.throws(() => normalizeBrowserUrl("chrome://settings"), /does not open chrome:/);
    assert.throws(() => normalizeBrowserUrl("javascript:alert(1)"), /does not open javascript:/);
    assert.equal(isAllowedUrl("devtools://devtools/bundled/inspector.html"), false);
    assert.equal(isAllowedUrl("about:config"), false);
    assert.equal(isAllowedUrl("data:text/html,hi"), true);
    assert.equal(isAllowedUrl("not a url"), false);
  });
});

describe("host bridge helpers", () => {
  it("derives the host socket URL", () => {
    assert.equal(browserHostUrl("ws://127.0.0.1:8618"), "ws://127.0.0.1:8618/ws/browser-host");
    assert.equal(browserHostUrl("ws://127.0.0.1:8618/"), "ws://127.0.0.1:8618/ws/browser-host");
    assert.equal(browserHostUrl("wss://h/ws/browser-host"), "wss://h/ws/browser-host");
  });

  it("backs off exponentially with jitter, capped", () => {
    const mid = () => 0.5; // no jitter
    assert.equal(nextBackoff(0, mid), 500);
    assert.equal(nextBackoff(500, mid), 1000);
    assert.equal(nextBackoff(8000, mid), 15000);
    assert.equal(nextBackoff(15000, mid), 15000);
    assert.ok(nextBackoff(1000, () => 0) >= 1600 && nextBackoff(1000, () => 0.999) <= 2400);
  });
});
