import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  compareVersions,
  getReleaseNotesUrl,
  isNewerVersion,
  isReleaseVersion,
} from "./version";

describe("version utilities", () => {
  it("parses and compares semver versions including prereleases", () => {
    assert.ok(compareVersions("0.2.0", "0.1.0") > 0);
    assert.ok(compareVersions("v0.1.1", "0.1.0") > 0);
    assert.equal(compareVersions("0.1.0", "0.1.0"), 0);
    assert.ok(compareVersions("0.1.0", "0.2.0") < 0);
    assert.ok(compareVersions("0.2.0", "0.2.0-rc.1") > 0);
    assert.ok(compareVersions("0.2.0-rc.2", "0.2.0-rc.1") > 0);
    assert.ok(compareVersions("0.2.0-rc.10", "0.2.0-rc.2") > 0);
  });

  it("ignores source/dev builds in isNewerVersion", () => {
    assert.equal(isReleaseVersion("0.1.0"), true);
    assert.equal(isReleaseVersion("v0.2.0-rc.1"), true);
    assert.equal(isReleaseVersion("dev"), false);
    assert.equal(isReleaseVersion("0.1.0-14-gf1415e96"), false);
    assert.equal(isReleaseVersion("0.1.0-dev"), false);

    assert.equal(isNewerVersion("0.2.0", "0.1.0"), true);
    assert.equal(isNewerVersion("0.2.0", "0.2.0"), false);
    assert.equal(isNewerVersion("0.2.0", "dev"), false);
    assert.equal(isNewerVersion("0.2.0", "0.1.0-14-gf1415e96"), false);
  });

  it("builds GitHub release URLs", () => {
    assert.equal(
      getReleaseNotesUrl("0.2.0"),
      "https://github.com/SnowingFox/ton618/releases/tag/v0.2.0",
    );
    assert.equal(
      getReleaseNotesUrl("v0.2.0"),
      "https://github.com/SnowingFox/ton618/releases/tag/v0.2.0",
    );
    assert.equal(
      getReleaseNotesUrl(),
      "https://github.com/SnowingFox/ton618/releases",
    );
  });
});
