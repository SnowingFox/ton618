import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, it } from "node:test";
import { migrateLegacyUserData, USER_DATA_DIR } from "./profile-migration";

// TON-187: the app is now "Galaxia"; the first launch moves the old "TON 618" profile.

const dirs: string[] = [];
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

function appData(): string {
  const dir = mkdtempSync(join(tmpdir(), "galaxia-appdata-"));
  dirs.push(dir);
  return dir;
}

describe("migrateLegacyUserData (TON-187)", () => {
  it("moves <appData>/TON 618 to <appData>/Galaxia", () => {
    const base = appData();
    const oldDir = join(base, "TON 618");
    mkdirSync(join(oldDir, "connection.json", ".."), { recursive: true });
    writeFileSync(join(oldDir, "connection.json"), '{"token":"x"}\n');
    writeFileSync(join(oldDir, "window-state.json"), "{}\n");

    const migrated = migrateLegacyUserData(base, join);
    assert.equal(migrated, join(base, USER_DATA_DIR));
    assert.equal(USER_DATA_DIR, "Galaxia");
    assert.equal(readFileSync(join(base, "Galaxia", "connection.json"), "utf8"), '{"token":"x"}\n');
    assert.equal(existsSync(oldDir), false);
    // Second launch: the new profile exists, nothing to do.
    assert.equal(migrateLegacyUserData(base, join), null);
  });

  it("never overwrites an existing Galaxia profile", () => {
    const base = appData();
    mkdirSync(join(base, "Galaxia"), { recursive: true });
    writeFileSync(join(base, "Galaxia", "connection.json"), "new\n");
    mkdirSync(join(base, "TON 618"), { recursive: true });
    writeFileSync(join(base, "TON 618", "connection.json"), "old\n");
    assert.equal(migrateLegacyUserData(base, join), null);
    assert.equal(readFileSync(join(base, "Galaxia", "connection.json"), "utf8"), "new\n");
    assert.equal(readFileSync(join(base, "TON 618", "connection.json"), "utf8"), "old\n");
  });

  it("does nothing on a fresh install", () => {
    const base = appData();
    assert.equal(migrateLegacyUserData(base, join), null);
    assert.equal(existsSync(join(base, "Galaxia")), false);
  });
});
