import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import {
  ShellToolView,
  plainShellOutput,
  splitShellExitHeader,
  tokenizeShellCommand,
} from "./shell-tool-view"

function kinds(command: string): Array<[string, string]> {
  return tokenizeShellCommand(command)
    .filter((t) => t.kind !== "space")
    .map((t) => [t.text, t.kind])
}

describe("tokenizeShellCommand", () => {
  test("colours command, subcommand, flags, strings, paths and operators", () => {
    expect(kinds(`git log -n 5 --stat | grep "fix" > out/log.txt`)).toEqual([
      ["git", "cmd"],
      ["log", "subcmd"],
      ["-n", "flag"],
      ["5", "arg"],
      ["--stat", "flag"],
      ["|", "operator"],
      ["grep", "cmd"],
      [`"fix"`, "string"],
      [">", "operator"],
      ["out/log.txt", "path"],
    ])
  })

  test("env assignments and wrappers precede the real command", () => {
    expect(kinds("CI=1 sudo make test")).toEqual([
      ["CI=1", "env"],
      ["sudo", "cmd"],
      ["make", "cmd"],
      ["test", "subcmd"],
    ])
  })

  test("a new line starts a new command unless it is continued", () => {
    expect(kinds("cd apps/web\nbun test")).toEqual([
      ["cd", "cmd"],
      ["apps/web", "path"],
      ["bun", "cmd"],
      ["test", "subcmd"],
    ])
    expect(kinds("ls \\\n  -la")).toEqual([
      ["ls", "cmd"],
      ["\\", "arg"],
      ["-la", "flag"],
    ])
  })

  test("heredoc bodies stay plain text", () => {
    const tokens = tokenizeShellCommand("cat > a.txt <<'EOF'\nhello | world\nEOF\necho done")
    expect(tokens.find((t) => t.kind === "heredoc")?.text).toBe("hello | world\n")
    expect(kinds("cat <<EOF\nx\nEOF\necho done").slice(-2)).toEqual([
      ["echo", "cmd"],
      ["done", "arg"],
    ])
    expect(tokens.map((t) => t.text).join("")).toBe(
      "cat > a.txt <<'EOF'\nhello | world\nEOF\necho done"
    )
  })
})

describe("shell output helpers", () => {
  test("splits the Exit code header off a failed result", () => {
    expect(splitShellExitHeader("Exit code 2\nboom")).toEqual({ exitCode: 2, output: "boom" })
    expect(splitShellExitHeader("Exit code 1")).toEqual({ exitCode: 1, output: "" })
    expect(splitShellExitHeader("all good")).toEqual({ output: "all good" })
  })

  test("drops ANSI escapes and carriage-return overwrites", () => {
    expect(plainShellOutput("\x1b[32mok\x1b[0m  pkg")).toBe("ok  pkg")
    expect(plainShellOutput("10%\r50%\r100%\ndone")).toBe("100%\ndone")
  })
})

describe("ShellToolView card", () => {
  test("shows the prompt, coloured command, plain output and a muted exit footer", () => {
    const html = renderToStaticMarkup(
      <ShellToolView variant="card" command="ls -la" output={"a\nb\n"} exitCode={0} />
    )
    expect(html).toContain(">$</span>")
    expect(html).toContain("text-shell-cmd")
    expect(html).toContain("text-shell-flag")
    expect(html).toContain('data-slot="shell-output"')
    expect(html).toContain("scroll-fade-b")
    expect(html).not.toMatch(/data-slot="shell-output"[^>]*>[^<]*<span class="text-/)
    expect(html).toMatch(/data-slot="shell-exit" class="text-muted-foreground-3">exit 0</)
  })

  test("non-zero exits read in the destructive colour, parsed from the output header", () => {
    const html = renderToStaticMarkup(
      <ShellToolView
        variant="card"
        command="go test ./..."
        status="error"
        output={"Exit code 1\n--- FAIL: TestX"}
      />
    )
    expect(html).toMatch(/data-slot="shell-exit" class="text-destructive">exit 1</)
    expect(html).not.toContain("Exit code 1")
  })

  test("the collapsed row stays monochrome", () => {
    const html = renderToStaticMarkup(<ShellToolView command="ls -la" output="a" exitCode={0} />)
    expect(html).toContain("Ran")
    expect(html).not.toContain("text-shell-")
  })
})
