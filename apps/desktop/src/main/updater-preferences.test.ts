import assert from "node:assert/strict";
import { afterEach, describe, it } from "node:test";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  DEFAULT_UPDATER_PREFERENCES,
  loadUpdaterPreferences,
  saveUpdaterPreferences,
  updaterPreferencesPath,
} from "./updater-preferences";

describe("updater-preferences", () => {
  const dirs: string[] = [];

  function makeTempDir(): string {
    const dir = mkdtempSync(join(tmpdir(), "galaxia-updater-prefs-"));
    dirs.push(dir);
    return dir;
  }

  afterEach(() => {
    for (const dir of dirs.splice(0)) {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("defaults to automaticUpdates enabled when file is missing or corrupt", async () => {
    const dir = makeTempDir();
    const filePath = updaterPreferencesPath(dir);

    assert.deepEqual(
      await loadUpdaterPreferences(filePath),
      DEFAULT_UPDATER_PREFERENCES,
    );

    writeFileSync(filePath, "{ invalid json", "utf8");
    assert.deepEqual(
      await loadUpdaterPreferences(filePath),
      DEFAULT_UPDATER_PREFERENCES,
    );

    writeFileSync(
      filePath,
      JSON.stringify({ automaticUpdates: "yes" }),
      "utf8",
    );
    assert.deepEqual(
      await loadUpdaterPreferences(filePath),
      DEFAULT_UPDATER_PREFERENCES,
    );
  });

  it("persists and reloads preferences atomically", async () => {
    const dir = makeTempDir();
    const filePath = updaterPreferencesPath(join(dir, "nested"));

    await saveUpdaterPreferences(filePath, { automaticUpdates: false });
    assert.deepEqual(JSON.parse(readFileSync(filePath, "utf8")), {
      automaticUpdates: false,
    });
    assert.deepEqual(await loadUpdaterPreferences(filePath), {
      automaticUpdates: false,
    });

    await saveUpdaterPreferences(filePath, { automaticUpdates: true });
    assert.deepEqual(await loadUpdaterPreferences(filePath), {
      automaticUpdates: true,
    });
  });
});
