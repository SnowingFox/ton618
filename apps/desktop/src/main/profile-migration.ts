/**
 * TON-187: the app is now "Galaxia" (productName), so Electron's default user data directory
 * changed from <appData>/TON 618 to <appData>/Galaxia. On first launch the old directory is
 * moved to the new one so the saved login, window state and updater preferences carry over.
 * Pure fs helpers, no Electron imports, so they are unit-tested under `bun test`.
 */
import { cpSync, existsSync, lstatSync, renameSync, rmSync } from "node:fs";

/** Pre-rename product name (TON 618) -> user data directory name under appData. */
export const LEGACY_USER_DATA_DIRS = ["TON 618", "ton618"] as const;
export const USER_DATA_DIR = "Galaxia";

/**
 * Moves the first existing legacy profile directory under appData to <appData>/Galaxia when
 * the new directory does not exist yet. Returns the new path when it migrated, else null.
 * Never touches anything when <appData>/Galaxia already exists.
 */
export function migrateLegacyUserData(
  appData: string,
  joinPath: (...parts: string[]) => string = (...parts) => parts.join("/"),
): string | null {
  const newDir = joinPath(appData, USER_DATA_DIR);
  if (existsSync(newDir)) return null;
  for (const name of LEGACY_USER_DATA_DIRS) {
    const oldDir = joinPath(appData, name);
    let st;
    try {
      st = lstatSync(oldDir);
    } catch {
      continue;
    }
    if (!st.isDirectory()) continue;
    try {
      renameSync(oldDir, newDir);
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== "EXDEV") return null;
      try {
        cpSync(oldDir, newDir, { recursive: true, verbatimSymlinks: true });
        rmSync(oldDir, { recursive: true, force: true });
      } catch {
        return null;
      }
    }
    return newDir;
  }
  return null;
}
