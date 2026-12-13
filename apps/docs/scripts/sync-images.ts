// Copies the shared screenshot master set (repo-root docs/images/) into
// public/images/ so pages can reference it as /images/<file>. Run before dev and build.
import { cpSync, existsSync, mkdirSync, readdirSync, rmSync } from "node:fs"
import { join, resolve } from "node:path"

const root = resolve(import.meta.dir, "..")
const from = resolve(root, "../../docs/images")
const to = join(root, "public/images")

rmSync(to, { recursive: true, force: true })
mkdirSync(to, { recursive: true })
if (existsSync(from)) {
  for (const file of readdirSync(from)) {
    if (/\.(webp|png|jpe?g|gif|svg)$/i.test(file)) cpSync(join(from, file), join(to, file))
  }
}
console.log(`sync-images: ${readdirSync(to).length} files -> public/images`)
