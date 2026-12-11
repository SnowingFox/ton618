import { mkdir, readFile, rename, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import type { UpdaterPreferences } from "../shared/ipc-types";

export const DEFAULT_UPDATER_PREFERENCES: UpdaterPreferences = {
  automaticUpdates: true,
};

export function updaterPreferencesPath(userDataPath: string): string {
  return join(userDataPath, "updater-preferences.json");
}

function parseUpdaterPreferences(value: unknown): UpdaterPreferences {
  if (
    typeof value === "object" &&
    value !== null &&
    typeof (value as { automaticUpdates?: unknown }).automaticUpdates ===
      "boolean"
  ) {
    return {
      automaticUpdates: (value as { automaticUpdates: boolean })
        .automaticUpdates,
    };
  }
  return { ...DEFAULT_UPDATER_PREFERENCES };
}

export async function loadUpdaterPreferences(
  filePath: string,
): Promise<UpdaterPreferences> {
  try {
    const raw = await readFile(filePath, "utf8");
    return parseUpdaterPreferences(JSON.parse(raw));
  } catch {
    return { ...DEFAULT_UPDATER_PREFERENCES };
  }
}

export async function saveUpdaterPreferences(
  filePath: string,
  preferences: UpdaterPreferences,
): Promise<void> {
  await mkdir(dirname(filePath), { recursive: true });
  const tempPath = `${filePath}.tmp`;
  await writeFile(tempPath, JSON.stringify(preferences, null, 2), "utf8");
  await rename(tempPath, filePath);
}
