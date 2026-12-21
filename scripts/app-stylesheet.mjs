// The web app's real stylesheet for headless Chromium tests that measure layout. Compiles
// apps/web/src/styles.css with Tailwind, using class candidates read from the given sources.
import { readFileSync } from "node:fs";
import path from "node:path";
import { compile } from "tailwindcss";

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const UI_PREFIX = "@ton618/ui/";

function resolveSheet(id, base) {
  if (id === "tailwindcss") return Bun.resolveSync("tailwindcss/index.css", REPO_ROOT);
  if (id.startsWith(UI_PREFIX)) return path.join(REPO_ROOT, "packages/ui", id.slice(UI_PREFIX.length));
  return path.resolve(base, id);
}

/** CSS for the classes used in `files` (repo-relative), fonts left to the system fallback. */
export async function appStylesheet(files) {
  const entry = path.join(REPO_ROOT, "apps/web/src/styles.css");
  const compiler = await compile(readFileSync(entry, "utf8"), {
    base: path.dirname(entry),
    loadStylesheet: async (id, base) => {
      const file = resolveSheet(id, base);
      return { path: file, base: path.dirname(file), content: readFileSync(file, "utf8") };
    },
  });
  const candidates = new Set();
  for (const file of files) {
    for (const token of readFileSync(path.join(REPO_ROOT, file), "utf8").split(/[\s"'`{}]+/)) {
      if (token) candidates.add(token);
    }
  }
  return compiler.build([...candidates]).replace(/@font-face\s*{[^}]*}/g, "");
}
