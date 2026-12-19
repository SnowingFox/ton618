import fs from "node:fs"
import path from "node:path"

const root = path.resolve("packages/views")
const allowlistPath = path.resolve("config/ui-primitives-allowlist.txt")
const rawControlPattern = /<(button|input|select|textarea)\b/g

function maskSource(source) {
  const chars = source.split("")
  let i = 0
  while (i < source.length) {
    if (source.startsWith("//", i)) {
      const end = source.indexOf("\n", i)
      const stop = end === -1 ? source.length : end
      chars.fill(" ", i, stop)
      i = stop
      continue
    }
    if (source.startsWith("/*", i)) {
      const close = source.indexOf("*/", i + 2)
      const stop = close === -1 ? source.length : close + 2
      chars.fill(" ", i, stop)
      i = stop
      continue
    }
    const quote = source[i]
    if (quote === '"' || quote === "'" || quote === "`") {
      let j = i + 1
      while (j < source.length) {
        if (source[j] === "\\") {
          j += 2
          continue
        }
        if (source[j] === quote) {
          j += 1
          break
        }
        j += 1
      }
      chars.fill(" ", i, j)
      i = j
      continue
    }
    i += 1
  }
  return chars.join("")
}

function readAllowlist() {
  const entries = new Set()
  if (!fs.existsSync(allowlistPath)) return entries
  const lines = fs.readFileSync(allowlistPath, "utf8").split(/\r?\n/)
  for (const [index, line] of lines.entries()) {
    const trimmed = line.trim()
    if (!trimmed || trimmed.startsWith("#")) continue
    const [file, tag, ...reasonParts] = trimmed.split("|")
    const reason = reasonParts.join("|").trim()
    if (!file || !tag || !reason) {
      throw new Error(`${path.relative(process.cwd(), allowlistPath)}:${index + 1} must be path|tag|reason`)
    }
    entries.add(`${file}|${tag}`)
  }
  return entries
}

function sourceFiles(directory) {
  const files = []
  for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
    const full = path.join(directory, entry.name)
    if (entry.isDirectory()) {
      if (!entry.name.startsWith(".") && entry.name !== "node_modules" && entry.name !== "dist") files.push(...sourceFiles(full))
      continue
    }
    if (!/\.(tsx|jsx)$/.test(entry.name) || /\.(test|spec)\./.test(entry.name)) continue
    files.push(full)
  }
  return files
}

const allowlist = readAllowlist()
const violations = []
for (const file of sourceFiles(root)) {
  const relative = path.relative(process.cwd(), file)
  const source = fs.readFileSync(file, "utf8")
  const masked = maskSource(source)
  for (const match of masked.matchAll(rawControlPattern)) {
    const tag = match[1]
    const line = source.slice(0, match.index).split("\n").length
    if (!allowlist.has(`${relative}|${tag}`)) violations.push(`${relative}:${line} <${tag}>`)
  }
}

if (violations.length) {
  console.error("Raw controls are not allowed in packages/views. Use packages/ui primitives or add a reasoned allowlist entry.")
  for (const violation of violations) console.error(`- ${violation}`)
  process.exit(1)
}
console.log("ok: packages/views uses shared UI primitives for button and form controls")
