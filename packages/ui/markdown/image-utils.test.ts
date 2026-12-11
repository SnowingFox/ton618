import { describe, expect, test } from "bun:test"

import {
  isLocalImageSrc,
  localImagePath,
  markdownUrlTransform,
  threadImageUrl,
} from "./image-utils"

describe("isLocalImageSrc", () => {
  test("treats file paths and file:// URLs as local", () => {
    for (const src of ["/tmp/a.png", "~/Desktop/a.png", "img/a.png", "./a.png", "../a.png", "file:///tmp/a.png"]) {
      expect(isLocalImageSrc(src)).toBe(true)
    }
  })

  test("leaves remote, inline and other schemes alone", () => {
    for (const src of ["https://x.dev/a.png", "http://x/a.png", "data:image/png;base64,AA", "blob:x", "//cdn/a.png", "javascript:alert(1)", "mailto:a@b", "#anchor", "", undefined]) {
      expect(isLocalImageSrc(src)).toBe(false)
    }
  })
})

describe("localImagePath", () => {
  test("decodes Markdown percent-encoding and strips file://", () => {
    expect(localImagePath("/tmp/my%20shot.png")).toBe("/tmp/my shot.png")
    expect(localImagePath("file:///tmp/%E9%A2%84%E8%A7%88.png")).toBe("/tmp/预览.png")
    expect(localImagePath("/tmp/100%.png")).toBe("/tmp/100%.png")
  })
})

describe("threadImageUrl", () => {
  test("builds the thread image endpoint URL", () => {
    expect(threadImageUrl("http://127.0.0.1:8618/", "t 1", "/tmp/a b.png")).toBe(
      "http://127.0.0.1:8618/api/threads/t%201/image?path=%2Ftmp%2Fa+b.png",
    )
    expect(threadImageUrl("", "t1", "img/a.png")).toBe("/api/threads/t1/image?path=img%2Fa.png")
  })
})

describe("markdownUrlTransform", () => {
  type HastElement = Parameters<typeof markdownUrlTransform>[2]
  const img: HastElement = { type: "element", tagName: "img", properties: {}, children: [] }
  const a: HastElement = { type: "element", tagName: "a", properties: {}, children: [] }

  test("keeps file: and data:image sources on images only", () => {
    expect(markdownUrlTransform("file:///tmp/a.png", "src", img)).toBe("file:///tmp/a.png")
    expect(markdownUrlTransform("data:image/png;base64,AA", "src", img)).toBe("data:image/png;base64,AA")
    expect(markdownUrlTransform("file:///tmp/a.png", "href", a)).toBe("")
    expect(markdownUrlTransform("data:text/html,<b>", "src", img)).toBe("")
    expect(markdownUrlTransform("javascript:alert(1)", "src", img)).toBe("")
    expect(markdownUrlTransform("/tmp/a.png", "src", img)).toBe("/tmp/a.png")
  })

  test("allows ton-entity:// on anchor href only", () => {
    expect(markdownUrlTransform("ton-entity://issue/ENG-42", "href", a)).toBe(
      "ton-entity://issue/ENG-42"
    )
    expect(markdownUrlTransform("ton-entity://pr/%23123", "href", a)).toBe(
      "ton-entity://pr/%23123"
    )
    expect(markdownUrlTransform("ton-entity://thread/TH-7", "href", a)).toBe(
      "ton-entity://thread/TH-7"
    )
    expect(markdownUrlTransform("ton-entity://issue/ENG-42", "src", img)).toBe("")
    expect(markdownUrlTransform("ton-entity://other/foo", "href", a)).toBe("")
  })
})
