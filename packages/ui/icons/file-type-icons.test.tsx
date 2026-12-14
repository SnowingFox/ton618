import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import {
  FileTypeIcon,
  FolderTypeIcon,
  fileTypeForName,
  fileTypeTint,
  type FileTypeId,
} from "./file-type-icons"

describe("fileTypeForName", () => {
  test("maps common source extensions", () => {
    const cases: Record<string, FileTypeId> = {
      "index.ts": "typescript",
      "vite.config.mts": "typescript",
      "button.tsx": "tsx",
      "main.js": "javascript",
      "server.cjs": "javascript",
      "App.jsx": "jsx",
      "package.json": "json",
      "tsconfig.jsonc": "json",
      "router.go": "go",
      "train.py": "python",
      "lib.rs": "rust",
      "guide.md": "markdown",
      "page.mdx": "markdown",
      "tokens.css": "css",
      "theme.scss": "sass",
      "index.html": "html",
      "ci.yml": "yaml",
      "config.yaml": "yaml",
      "Cargo.toml": "toml",
      "deploy.sh": "shell",
      "setup.zsh": "shell",
      "schema.sql": "database",
      "logo.svg": "svg",
      "shot.png": "image",
      "photo.JPG": "image",
      "hero.webp": "image",
      "spinner.gif": "image",
      "notes.txt": "text",
      "data.csv": "table",
      "fix.patch": "diff",
    }
    for (const [name, type] of Object.entries(cases)) {
      expect([name, fileTypeForName(name)]).toEqual([name, type])
    }
  })

  test("whole names win over the extension", () => {
    expect(fileTypeForName("Dockerfile")).toBe("docker")
    expect(fileTypeForName("Dockerfile.prod")).toBe("docker")
    expect(fileTypeForName("docker-compose.yml")).toBe("docker")
    expect(fileTypeForName("compose.dev.yaml")).toBe("docker")
    expect(fileTypeForName("Makefile")).toBe("makefile")
    expect(fileTypeForName("go.mod")).toBe("go")
    expect(fileTypeForName("go.sum")).toBe("lock")
    expect(fileTypeForName("bun.lock")).toBe("lock")
    expect(fileTypeForName("pnpm-lock.yaml")).toBe("lock")
    expect(fileTypeForName("package-lock.json")).toBe("lock")
    expect(fileTypeForName("Cargo.lock")).toBe("lock")
    expect(fileTypeForName(".gitignore")).toBe("git")
    expect(fileTypeForName(".env")).toBe("env")
    expect(fileTypeForName(".env.local")).toBe("env")
    expect(fileTypeForName("production.env")).toBe("env")
    expect(fileTypeForName("README.md")).toBe("readme")
    expect(fileTypeForName("readme")).toBe("readme")
    expect(fileTypeForName("LICENSE")).toBe("license")
    expect(fileTypeForName("LICENSE-MIT")).toBe("license")
    expect(fileTypeForName(".npmrc")).toBe("config")
    expect(fileTypeForName("requirements.txt")).toBe("python")
  })

  test("uses only the base name of a path", () => {
    expect(fileTypeForName("server/internal/turn/bot_preamble_test.go")).toBe("go")
    expect(fileTypeForName("/workspace/app/README.md")).toBe("readme")
    expect(fileTypeForName("C:\\repo\\src\\main.rs")).toBe("rust")
    expect(fileTypeForName("deploy/Dockerfile")).toBe("docker")
  })

  test("unknown, extensionless and empty names fall back to a plain file", () => {
    expect(fileTypeForName("")).toBe("file")
    expect(fileTypeForName("notes")).toBe("file")
    expect(fileTypeForName("archive.xyz")).toBe("file")
    expect(fileTypeForName("trailing.")).toBe("file")
    expect(fileTypeForName(".hidden")).toBe("file")
  })

  test("every type has a tint, plain files stay neutral", () => {
    expect(fileTypeTint("typescript")).toBe("blue")
    expect(fileTypeTint("go")).toBe("cyan")
    expect(fileTypeTint("file")).toBe("neutral")
    expect(fileTypeTint("lock")).toBe("neutral")
  })
})

describe("FileTypeIcon", () => {
  test("renders a tinted, decorative svg for the type", () => {
    const html = renderToStaticMarkup(<FileTypeIcon name="bot_preamble_test.go" className="size-3.5" />)
    expect(html).toContain('data-file-type="go"')
    expect(html).toContain("text-file-cyan")
    expect(html).toContain("size-3.5")
    expect(html).toContain('aria-hidden="true"')
    expect(html).toContain('fill="currentColor"')
  })

  test("mono drops the tint", () => {
    const html = renderToStaticMarkup(<FileTypeIcon name="index.ts" mono />)
    expect(html).not.toContain("text-file-")
  })

  test("folders render closed and open", () => {
    const closed = renderToStaticMarkup(<FolderTypeIcon />)
    const open = renderToStaticMarkup(<FolderTypeIcon open />)
    expect(closed).toContain("text-file-folder")
    expect(open).toContain("data-folder-open")
    expect(open).not.toEqual(closed)
  })
})
