import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"

import {
  buildEntityHref,
  parseEntityHref,
  parseEntityToken,
  remarkInlineEntities,
  tokenizeEntities,
} from "./entity-utils"
import { Markdown, matchFileLink } from "./Markdown"
import { MarkdownEntityResolverProvider } from "./MarkdownEntityResolver"

describe("entity-utils tokenization", () => {
  test("recognizes PR references: owner/repo#123, repo#123, #123, and GitHub PR URLs", () => {
    const segs = tokenizeEntities(
      "Merged acme/web#42, api#7, #19, and https://github.com/acme/ton618/pull/108."
    )
    const entities = segs.filter((s) => s.type === "entity").map((s) => s.ref)
    expect(entities).toEqual([
      { kind: "pr", raw: "acme/web#42", id: "acme/web#42", owner: "acme", repo: "web", number: 42 },
      { kind: "pr", raw: "api#7", id: "api#7", repo: "api", number: 7 },
      { kind: "pr", raw: "#19", id: "#19", number: 19 },
      {
        kind: "pr",
        raw: "https://github.com/acme/ton618/pull/108",
        id: "acme/ton618#108",
        owner: "acme",
        repo: "ton618",
        number: 108,
        url: "https://github.com/acme/ton618/pull/108",
      },
    ])
    // Trailing period stays plain text.
    expect(segs[segs.length - 1]).toEqual({ type: "text", value: "." })
  })

  test("recognizes thread references: TH-123 and thread:<id>", () => {
    const segs = tokenizeEntities("See TH-42 and thread:abc_123.xyz for context.")
    const entities = segs.filter((s) => s.type === "entity").map((s) => s.ref)
    expect(entities).toEqual([
      { kind: "thread", raw: "TH-42", id: "TH-42" },
      { kind: "thread", raw: "thread:abc_123.xyz", id: "abc_123.xyz" },
    ])
  })

  test("recognizes issue keys and excludes standard technical prefixes + TH", () => {
    const segs = tokenizeEntities(
      "Fixed ENG-123, TON-9, A1-42; ignored UTF-8, HTTP-2, ISO-8601, SHA-256, AES-256, RFC-7231, X86-64, EC2-1, S3-2, K8S-1, V1-2, V2-3."
    )
    const entities = segs.filter((s) => s.type === "entity").map((s) => s.ref)
    expect(entities).toEqual([
      { kind: "issue", raw: "ENG-123", id: "ENG-123", prefix: "ENG", number: 123 },
      { kind: "issue", raw: "TON-9", id: "TON-9", prefix: "TON", number: 9 },
      { kind: "issue", raw: "A1-42", id: "A1-42", prefix: "A1", number: 42 },
    ])
  })

  test("avoids false positives inside paths, hex colors, non-PR URLs, and compound identifiers", () => {
    const segs = tokenizeEntities(
      "Path foo/bar/baz#123, color #123abc, url https://example.com/ENG-42#99, hyphen foo-ENG-42 and ENG-42-beta and foo-TH-7."
    )
    const entities = segs.filter((s) => s.type === "entity")
    expect(entities).toEqual([])
  })

  test("round-trips entity href encoding and decoding", () => {
    const samples = [
      "acme/web#42",
      "repo#7",
      "#19",
      "https://github.com/acme/web/pull/108",
      "ENG-42",
      "TH-12",
      "thread:sess_99",
    ]
    for (const raw of samples) {
      const parsed = parseEntityToken(raw)
      expect(parsed).not.toBeNull()
      const href = buildEntityHref(parsed!)
      expect(href.startsWith(`ton-entity://${parsed!.kind}/`)).toBe(true)
      expect(parseEntityHref(href)).toEqual(parsed)
    }

    expect(parseEntityHref("https://example.com")).toBeNull()
    expect(parseEntityHref("ton-entity://unknown/ENG-1")).toBeNull()
    expect(parseEntityHref("ton-entity://issue/UTF-8")).toBeNull()
    expect(parseEntityHref("ton-entity://pr/ENG-1")).toBeNull()
  })
})

describe("remarkInlineEntities", () => {
  test("splits text nodes and skips code, inlineCode, link, linkReference, image, html", () => {
    const tree = {
      type: "root",
      children: [
        {
          type: "paragraph",
          children: [
            { type: "text", value: "Fixes ENG-42 and #15 in TH-9" },
            { type: "inlineCode", value: "ENG-99 #10" },
            {
              type: "link",
              url: "https://example.com",
              children: [{ type: "text", value: "ENG-88" }],
            },
            {
              type: "linkReference",
              children: [{ type: "text", value: "ENG-77" }],
            },
            { type: "image", url: "ENG-66.png" },
            { type: "html", value: "<span>ENG-55</span>" },
          ],
        },
        {
          type: "code",
          value: "const x = 'ENG-44 #12 TH-3'",
        },
      ],
    }

    const plugin = remarkInlineEntities()
    plugin(tree)

    const pChildren = tree.children[0]!.children!
    // Text node split into: "Fixes ", link(ENG-42), " and ", link(#15), " in ", link(TH-9)
    expect(pChildren[0]).toEqual({ type: "text", value: "Fixes " })
    expect(pChildren[1]).toEqual({
      type: "link",
      url: "ton-entity://issue/ENG-42",
      children: [{ type: "text", value: "ENG-42" }],
    })
    expect(pChildren[2]).toEqual({ type: "text", value: " and " })
    expect(pChildren[3]).toEqual({
      type: "link",
      url: "ton-entity://pr/%2315",
      children: [{ type: "text", value: "#15" }],
    })
    expect(pChildren[4]).toEqual({ type: "text", value: " in " })
    expect(pChildren[5]).toEqual({
      type: "link",
      url: "ton-entity://thread/TH-9",
      children: [{ type: "text", value: "TH-9" }],
    })

    // Skipped nodes remain untouched.
    expect(pChildren[6]).toEqual({ type: "inlineCode", value: "ENG-99 #10" })
    expect(pChildren[7]).toEqual({
      type: "link",
      url: "https://example.com",
      children: [{ type: "text", value: "ENG-88" }],
    })
    expect(pChildren[8]).toEqual({
      type: "linkReference",
      children: [{ type: "text", value: "ENG-77" }],
    })
    expect(pChildren[9]).toEqual({ type: "image", url: "ENG-66.png" })
    expect(pChildren[10]).toEqual({ type: "html", value: "<span>ENG-55</span>" })
    expect(tree.children[1]).toEqual({ type: "code", value: "const x = 'ENG-44 #12 TH-3'" })
  })

  describe("inline code holding a single entity token", () => {
    const run = (value: string): unknown => {
      const tree = {
        type: "root",
        children: [{ type: "paragraph", children: [{ type: "inlineCode", value }] }],
      }
      remarkInlineEntities()(tree)
      return tree.children[0]!.children[0]!
    }
    const codeLink = (url: string, raw: string) => ({
      type: "link",
      url,
      children: [{ type: "text", value: raw }],
      data: { hProperties: { dataEntityCode: "true" } },
    })

    test("issue code `SKI-5` becomes an entity link", () => {
      expect(run("SKI-5")).toEqual(codeLink("ton-entity://issue/SKI-5", "SKI-5"))
    })

    test("surrounding whitespace is trimmed", () => {
      expect(run(" SKI-5 ")).toEqual(codeLink("ton-entity://issue/SKI-5", "SKI-5"))
    })

    test("thread code `TH-12` becomes a thread link", () => {
      expect(run("TH-12")).toEqual(codeLink("ton-entity://thread/TH-12", "TH-12"))
    })

    test("PR refs and GitHub PR URLs become PR links", () => {
      expect(run("repo#42")).toEqual(codeLink("ton-entity://pr/repo%2342", "repo#42"))
      expect(run("https://github.com/o/r/pull/4")).toEqual(
        codeLink(
          `ton-entity://pr/${encodeURIComponent("https://github.com/o/r/pull/4")}`,
          "https://github.com/o/r/pull/4"
        )
      )
    })

    test("partial matches stay inline code", () => {
      expect(run("foo SKI-5")).toEqual({ type: "inlineCode", value: "foo SKI-5" })
      expect(run("SKI-5 SKI-6")).toEqual({ type: "inlineCode", value: "SKI-5 SKI-6" })
      expect(run("SKI-5.")).toEqual({ type: "inlineCode", value: "SKI-5." })
      expect(run("https://github.com/o/r/pull/4/files")).toEqual({
        type: "inlineCode",
        value: "https://github.com/o/r/pull/4/files",
      })
    })

    test("excluded prefixes stay inline code", () => {
      expect(run("UTF-8")).toEqual({ type: "inlineCode", value: "UTF-8" })
      expect(run("SHA-256")).toEqual({ type: "inlineCode", value: "SHA-256" })
    })

    test("fenced code with a lone entity token is untouched", () => {
      const tree = {
        type: "root",
        children: [{ type: "code", value: "SKI-5" }],
      }
      remarkInlineEntities()(tree)
      expect(tree.children[0]).toEqual({ type: "code", value: "SKI-5" })
    })
  })
})

describe("Markdown integration (entities, file links, visual fences)", () => {
  test("matchFileLink recognizes workspace-relative files, trailing-slash dirs, and absolute/home/dot paths", () => {
    expect(matchFileLink("src/foo.ts")).toEqual({ isDir: false })
    expect(matchFileLink("AGENTS.md")).toEqual({ isDir: false })
    expect(matchFileLink("CREW.md")).toEqual({ isDir: false })
    expect(matchFileLink("server/internal/api/")).toEqual({ isDir: true })
    expect(matchFileLink("/tmp/demo.tsx")).toEqual({ isDir: false })
    expect(matchFileLink("~/notes/plan.md")).toEqual({ isDir: false })
    expect(matchFileLink("./packages/ui/")).toEqual({ isDir: true })

    expect(matchFileLink("https://example.com/src/foo.ts")).toBeNull()
    expect(matchFileLink("https://example.com/server/api/")).toBeNull()
    expect(matchFileLink("example.com")).toBeNull()
    expect(matchFileLink("ton-entity://issue/ENG-42")).toBeNull()
    expect(matchFileLink("#heading")).toBeNull()
  })

  test("renders resolved entities inline and keeps unresolved entities as plain text with zero links", () => {
    const unresolvedHtml = renderToStaticMarkup(
      React.createElement(Markdown, {
        mode: "full",
        children: "Check ENG-42, #123, TH-7, and UTF-8.",
      })
    )
    expect(unresolvedHtml).not.toContain("<a ")
    expect(unresolvedHtml).not.toContain("ton-entity://")
    expect(unresolvedHtml).toContain("ENG-42")
    expect(unresolvedHtml).toContain("#123")
    expect(unresolvedHtml).toContain("TH-7")
    expect(unresolvedHtml).toContain("UTF-8")

    const resolvedHtml = renderToStaticMarkup(
      React.createElement(MarkdownEntityResolverProvider, {
        resolveEntity: (ref) =>
          ref.kind === "issue"
            ? React.createElement(
                "span",
                { "data-entity": ref.id, key: ref.id },
                `Issue:${ref.id}`
              )
            : null,
        children: React.createElement(Markdown, {
          mode: "full",
          children: "See ENG-42 and #999 plus https://github.com/acme/web/pull/5",
        }),
      })
    )
    expect(resolvedHtml).toContain('data-entity="ENG-42"')
    expect(resolvedHtml).toContain("Issue:ENG-42")
    // Unresolved #999 falls back to verbatim plain text (no broken link)
    expect(resolvedHtml).toContain("#999")
    expect(resolvedHtml).not.toContain("ton-entity://")
    // Unresolved GitHub PR URL remains a normal working external link
    expect(resolvedHtml).toContain('href="https://github.com/acme/web/pull/5"')
  })

  test("inline-code entity tokens render as chips when resolved and as inline code otherwise", () => {
    const md = [
      "| Issue | Title |",
      "| --- | --- |",
      "| `SKI-5` | CI workflow |",
      "| `SKI-404` | Unknown |",
      "",
      "Run `foo SKI-5` and check `UTF-8`.",
    ].join("\n")
    const html = renderToStaticMarkup(
      React.createElement(MarkdownEntityResolverProvider, {
        resolveEntity: (ref) =>
          ref.kind === "issue" && ref.id === "SKI-5"
            ? React.createElement("span", { "data-entity": ref.id }, `Issue:${ref.id}`)
            : null,
        children: React.createElement(Markdown, { mode: "full", children: md }),
      })
    )
    expect(html).toContain('data-entity="SKI-5"')
    expect(html).not.toContain("ton-entity://")
    // Unresolved code entity falls back to inline code, not bare text.
    expect(html).toMatch(/<code[^>]*>SKI-404<\/code>/)
    expect(html).toMatch(/<code[^>]*>foo SKI-5<\/code>/)
    expect(html).toMatch(/<code[^>]*>UTF-8<\/code>/)
    // Short inline code never wraps mid-token.
    expect(html).toMatch(/<code class="[^"]*whitespace-nowrap[^"]*">UTF-8<\/code>/)
  })

  test("resolves bare GFM-autolinked GitHub PR URLs when resolver handles PRs", () => {
    const html = renderToStaticMarkup(
      React.createElement(MarkdownEntityResolverProvider, {
        resolveEntity: (ref) =>
          ref.kind === "pr"
            ? React.createElement("span", { "data-pr": ref.id }, `PR:${ref.id}`)
            : null,
        children: React.createElement(Markdown, {
          mode: "minimal",
          children: "Review https://github.com/acme/ton618/pull/42 now.",
        }),
      })
    )
    expect(html).toContain('data-pr="acme/ton618#42"')
    expect(html).toContain("PR:acme/ton618#42")
  })

  test("routes svg, chart, viz, files, and tree fences to visual blocks without auto-opening files", () => {
    let opened = 0
    const md = [
      "```svg",
      '<svg viewBox="0 0 20 20"><title>Badge</title><script>alert(1)</script><circle cx="10" cy="10" r="8"/></svg>',
      "```",
      "",
      "```chart",
      '{"title":"Throughput","stats":[{"label":"Peak","value":420}],"type":"line","xLabels":["01","02","03"],"series":[{"key":"a","label":"API","values":[100,420,310]}]}',
      "```",
      "",
      "```files",
      "packages/ui/markdown/",
      "packages/ui/markdown/ChartBlock.tsx — Interactive chart",
      "```",
    ].join("\n")

    const html = renderToStaticMarkup(
      React.createElement(Markdown, {
        mode: "full",
        onFileClick: () => {
          opened++
        },
        children: md,
      })
    )

    expect(html).toContain('data-slot="svg-block"')
    expect(html).toContain("Badge")
    expect(html).not.toContain("<script")
    expect(html).toContain('data-slot="chart-block"')
    expect(html).toContain("Throughput")
    expect(html).toContain("420")
    expect(html).toContain('data-slot="file-list-block"')
    expect(html).toContain("ChartBlock.tsx")
    expect(html).toContain("Browse")
    expect(html).toContain("Open")
    expect(opened).toBe(0)
  })

  test("routes viz and tree aliases and falls back to CodeBlock while streaming or invalid", () => {
    const md = [
      "```viz",
      '{"title":"Bars","views":[{"id":"b","label":"Bar","type":"bar","xLabels":["A","B"],"series":[{"key":"x","label":"X","values":[10,20]},{"key":"y","label":"Y","values":[5,15]}]},{"id":"s","label":"Step","type":"step","xLabels":["A","B"],"series":[{"key":"x","label":"X","values":[10,20]}]}]}',
      "```",
      "",
      "```tree",
      "src/",
      "└── index.ts — Entry",
      "```",
      "",
      "```chart",
      "{invalid json",
      "```",
      "",
      "```svg",
      "<svg><rect width=\"10\"",
    ].join("\n")

    const html = renderToStaticMarkup(
      React.createElement(Markdown, {
        mode: "full",
        children: md,
      })
    )

    expect(html).toContain('data-slot="chart-block"')
    expect(html).toContain("Bars")
    expect(html).toContain('role="tablist"')
    expect(html).toContain('data-slot="file-list-block"')
    expect(html).toContain("index.ts")
    // Invalid chart JSON and unclosed streaming SVG both fall back to CodeBlock
    expect(html).toContain('data-slot="code-block"')
    expect(html).not.toContain('data-slot="svg-block"')
  })
})

describe("typed mentions", () => {
  const draw = (text: string) =>
    renderToStaticMarkup(
      React.createElement(
        MarkdownEntityResolverProvider,
        { resolveEntity: (ref: { kind: string; raw: string }) => (ref.kind === "mention" ? React.createElement("i", null, ref.raw) : null) } as never,
        React.createElement(Markdown, { mode: "full" } as never, text)
      )
    )

  test("become chips in prose, with their punctuation left outside", () => {
    expect(draw("Ask @captain:atlas. See @issue:TON-4, not mail@thread:TH-3")).toContain("Ask <i>@captain:atlas</i>. See <i>@issue:TON-4</i>, not mail@thread:TH-3")
  })

  test("end where Chinese punctuation begins, with prose right behind it", () => {
    for (const [mark, close] of [["，", ""], ["。", ""], ["、", ""], ["（", "）"], ["“", "”"]]) {
      expect(draw(`请 @captain:atlas${mark}看一下${close}`)).toContain(`请 <i>@captain:atlas</i>${mark}看一下${close}`)
    }
    expect(draw("@person:小明，你好")).toContain("<i>@person:小明</i>，你好")
  })

  // TH-2764's cases (review of #410).
  test.each(["~~~txt\n@issue:TON-4\n~~~", "    @issue:TON-4", "``value @issue:TON-4``", "`@issue:TON-4`"])("code stays literal: %s", (code) => {
    const html = draw(`Refer to @issue:TON-4.\n\n${code}`)
    expect(html.match(/<i>/g)).toHaveLength(1)
    expect(html).toContain("@issue:TON-4</")
  })
})
