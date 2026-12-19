import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { ENV_PREFIX, LEGACY_ENV_PREFIX, normalizeLegacyEnv } from "./env-compat";

describe("desktop legacy env names (TON-187)", () => {
  it("maps TON618_* to GALAXIA_* when the new name is unset", () => {
    assert.equal(ENV_PREFIX, "GALAXIA_");
    assert.equal(LEGACY_ENV_PREFIX, "TON618_");
    const { env, legacy } = normalizeLegacyEnv({
      TON618_DESKTOP_USER_DATA: "/tmp/profile",
      TON618_REMOTE_URL: "https://old.example",
      GALAXIA_REMOTE_URL: "https://new.example",
      PATH: "/usr/bin",
    });
    assert.equal(env.GALAXIA_DESKTOP_USER_DATA, "/tmp/profile");
    assert.equal(env.GALAXIA_REMOTE_URL, "https://new.example", "the new name wins when both are set");
    assert.deepEqual(legacy, ["TON618_DESKTOP_USER_DATA"]);
    assert.equal(env.PATH, "/usr/bin");
  });

  it("returns no legacy names when only GALAXIA_* is used", () => {
    const { env, legacy } = normalizeLegacyEnv({ GALAXIA_DAEMON_BIN: "/x", TON618_: "ignored" });
    assert.deepEqual(legacy, []);
    assert.equal(env.GALAXIA_DAEMON_BIN, "/x");
  });
});
