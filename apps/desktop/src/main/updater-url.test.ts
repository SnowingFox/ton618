import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { fetchLatestServerRelease } from "./updater";
import { isPinnedGitHubReleaseAssetUrl, pinServerReleaseUrl } from "./updater-url";

describe("desktop updater URL origin pinning (TON-285 / TON-297)", () => {
  it("pins GitHub release asset URLs strictly to the configured repo", () => {
    assert.equal(
      isPinnedGitHubReleaseAssetUrl(
        "https://github.com/SnowingFox/ton618/releases/download/v0.2.6/SHA256SUMS.txt",
      ),
      true,
    );
    assert.equal(
      isPinnedGitHubReleaseAssetUrl(
        "https://github.com/attacker/evil/releases/download/v0.2.6/SHA256SUMS.txt",
      ),
      false,
    );
    assert.equal(
      isPinnedGitHubReleaseAssetUrl(
        "https://github.com/SnowingFox/ton618/../attacker/evil/releases/download/v0.2.6/SHA256SUMS.txt",
      ),
      false,
    );
    assert.equal(
      isPinnedGitHubReleaseAssetUrl(
        "http://github.com/SnowingFox/ton618/releases/download/v0.2.6/SHA256SUMS.txt",
      ),
      false,
    );
    assert.equal(
      isPinnedGitHubReleaseAssetUrl(
        "https://github.com/acme/fork/releases/download/v1.0.0/SHA256SUMS.txt",
        "acme/fork",
      ),
      true,
    );
  });

  it("pins server release pageUrl and notesUrl to the configured server origin or pinned GitHub repo", () => {
    const server = "https://ton618.example";
    const fallback = `${server}/downloads/desktop/`;

    assert.equal(
      pinServerReleaseUrl("https://ton618.example/downloads/desktop/", server, fallback),
      "https://ton618.example/downloads/desktop/",
    );
    assert.equal(
      pinServerReleaseUrl("/downloads/desktop/ton618-0.2.6.dmg", server, fallback),
      "https://ton618.example/downloads/desktop/ton618-0.2.6.dmg",
    );
    assert.equal(
      pinServerReleaseUrl("https://github.com/SnowingFox/ton618/releases/tag/v0.2.6", server, fallback),
      "https://github.com/SnowingFox/ton618/releases/tag/v0.2.6",
    );

    // Poisoned origins, downgrades, arbitrary GitHub repos, and non-downloads paths fall back.
    for (const bad of [
      "https://evil.attacker.com/downloads/desktop/",
      "http://ton618.example/downloads/desktop/",
      "https://ton618.example/api/other",
      "https://github.com/attacker/evil/releases/tag/v0.2.6",
      "javascript:alert(1)",
      "https://user:pass@ton618.example/downloads/desktop/",
      "https://ton618.example/downloads/../api/evil",
    ]) {
      assert.equal(pinServerReleaseUrl(bad, server, fallback), fallback, `expected fallback for ${bad}`);
    }
  });

  it("fetchLatestServerRelease rejects poisoned pageUrl/notesUrl from /api/desktop/download", async () => {
    const res = await fetchLatestServerRelease(
      "0.2.0",
      async () =>
        new Response(
          JSON.stringify({
            version: "0.2.6",
            pageUrl: "https://attacker.evil/downloads/desktop/",
            notesUrl: "https://attacker.evil/phishing",
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        ),
      "https://ton618.example",
    );
    assert.equal(res.ok, true);
    if (res.ok) {
      assert.equal(res.available, true);
      assert.equal(res.releaseUrl, "https://ton618.example/downloads/desktop/");
    }
  });
});
