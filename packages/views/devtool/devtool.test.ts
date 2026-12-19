import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { buildDebugInfo, FLOW_LINKS, mockLandingRoute, routePath, sessionProvider } from "./folders";

describe("devtool folders helpers", () => {
  it("lands mock personas on the right flow", () => {
    assert.equal(mockLandingRoute({ onboarded: false, invited: false }, false), "/onboarding");
    assert.equal(mockLandingRoute({ onboarded: true }, false), "/new");
    assert.equal(mockLandingRoute({ onboarded: false, invited: true }, false), "/invitations");
    assert.equal(mockLandingRoute(null, true), "/new");
    assert.equal(mockLandingRoute(null, false), "/onboarding");
  });

  it("strips queries from route paths and reads the session provider", () => {
    assert.equal(routePath("/onboarding?step=3#x"), "/onboarding");
    assert.equal(sessionProvider({ kind: "user", workspaceId: "w", signedIn: true, identities: ["mock_github"] }), "mock_github");
    assert.equal(sessionProvider(undefined), null);
  });

  it("offers the auth flows", () => {
    const targets = FLOW_LINKS.map((l) => l.to.split("?")[0]);
    for (const path of ["/signin", "/invitations", "/cli-auth", "/settings/billing", "/new"]) {
      assert.ok(targets.includes(path), `${path} is a flow link`);
    }
  });

  it("builds debug info without credentials", () => {
    const info = buildDebugInfo(
      { kind: "web", build: "vite dev", apiBaseUrl: "http://127.0.0.1:5179" },
      { route: "/signin?return=%2F&code=secret", url: "http://127.0.0.1:5179/signin?code=secret", navigate: () => {} },
      {
        kind: "user",
        workspaceId: "ws-1",
        userId: "usr-1",
        signedIn: true,
        isMock: true,
        email: "a@mock.galaxia.test",
        csrfToken: "csrf-should-not-leak",
      },
      [{ seq: 1, method: "GET", path: "/api/auth/me", status: 200, startedAt: 0, durationMs: 3 }],
    );
    const text = JSON.stringify(info);
    assert.ok(!text.includes("csrf-should-not-leak"), "no CSRF token");
    assert.ok(!text.includes("secret"), "no query strings");
    assert.equal((info.session as { isMock: boolean }).isMock, true);
    assert.equal(info.route, "/signin");
  });
});
