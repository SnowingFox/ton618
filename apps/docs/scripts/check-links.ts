// Dead-link check for the docs content. Every internal link in content/docs
// (markdown links, href="..." props, and <Screenshot src>) must resolve to a page,
// an existing heading anchor on that page, or a file in the shared screenshot set.
//
//   bun run check:links
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs"
import { join, relative, resolve } from "node:path"
import GithubSlugger from "github-slugger"

const root = resolve(import.meta.dir, "..")
const contentDir = join(root, "content/docs")
const imagesDir = resolve(root, "../../docs/images")

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name)
    return statSync(p).isDirectory() ? walk(p) : p.endsWith(".mdx") ? [p] : []
  })
}

function urlOf(file: string): string {
  const rel = relative(contentDir, file).replace(/\.mdx$/, "")
  const parts = rel.split("/")
  if (parts.at(-1) === "index") parts.pop()
  return ["/docs", ...parts].join("/").replace(/\/$/, "")
}

/** Heading anchors the way Fumadocs generates them (github-slugger over heading text). */
function anchorsOf(body: string): Set<string> {
  const slugger = new GithubSlugger()
  const anchors = new Set<string>()
  let inFence = false
  for (const line of body.split("\n")) {
    if (/^\s*```/.test(line)) inFence = !inFence
    if (inFence) continue
    const m = /^#{1,6}\s+(.+?)\s*(?:\[#([\w-]+)\])?\s*$/.exec(line)
    if (!m) continue
    if (m[2]) {
      anchors.add(m[2])
      continue
    }
    const plain = m[1]
      .replace(/`([^`]*)`/g, "$1")
      .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
      .replace(/[*_]/g, "")
      .replace(/\\([<>{}*])/g, "$1")
    anchors.add(slugger.slug(plain))
  }
  return anchors
}

const files = walk(contentDir)
const pages = new Map<string, Set<string>>()
const bodies = new Map<string, string>()
for (const f of files) {
  const body = readFileSync(f, "utf8")
  bodies.set(f, body)
  pages.set(urlOf(f), anchorsOf(body))
}

const errors: string[] = []
const linkRe = /\]\((\/[^)\s]+|#[^)\s]+)\)|href=["'](\/[^"']+|#[^"']+)["']/g
const shotRe = /<Screenshot[^>]*\bsrc=["']([^"']+)["']/g
const imgRe = /!\[[^\]]*\]\((\/images\/[^)\s]+)\)/g

for (const [file, body] of bodies) {
  const here = urlOf(file)
  const rel = relative(root, file)
  // Strip fenced code so example URLs in code are not checked.
  const prose = body.replace(/^```[\s\S]*?^```/gm, "")
  for (const m of prose.matchAll(linkRe)) {
    const target = m[1] ?? m[2]
    if (target.startsWith("/images/")) continue
    const [path, hash] = target.split("#")
    const url = (path || here).replace(/\/$/, "")
    if (!url.startsWith("/docs")) {
      if (!["/llms.txt"].includes(url) && !url.startsWith("/api/drive/")) errors.push(`${rel}: link outside /docs: ${target}`)
      continue
    }
    const anchors = pages.get(url)
    if (!anchors) {
      errors.push(`${rel}: dead link ${target}`)
      continue
    }
    if (hash && !anchors.has(hash)) errors.push(`${rel}: missing anchor ${target}`)
  }
  for (const m of prose.matchAll(shotRe)) {
    if (!existsSync(join(imagesDir, m[1]))) errors.push(`${rel}: missing screenshot docs/images/${m[1]}`)
  }
  for (const m of prose.matchAll(imgRe)) {
    if (!existsSync(join(imagesDir, m[1].replace("/images/", "")))) errors.push(`${rel}: missing image ${m[1]}`)
  }
}

// Every page listed in a meta.json must exist.
function checkMeta(dir: string) {
  const metaPath = join(dir, "meta.json")
  if (existsSync(metaPath)) {
    const meta = JSON.parse(readFileSync(metaPath, "utf8")) as { pages?: string[] }
    for (const entry of meta.pages ?? []) {
      if (entry.startsWith("---") || entry === "...") continue
      const name = entry.replace(/^\.\.\./, "")
      if (!existsSync(join(dir, `${name}.mdx`)) && !existsSync(join(dir, name))) {
        errors.push(`${relative(root, metaPath)}: no page or folder "${name}"`)
      }
    }
  }
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) checkMeta(p)
  }
}
checkMeta(contentDir)

if (errors.length) {
  console.error(errors.join("\n"))
  console.error(`\n${errors.length} broken link(s) across ${files.length} pages.`)
  process.exit(1)
}
console.log(`check-links: ${files.length} pages, all internal links resolve.`)
