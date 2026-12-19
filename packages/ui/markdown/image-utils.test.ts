import { describe, expect, test } from "bun:test"

import {
  isLocalImageSrc,
  isServerAssetSrc,
  localImagePath,
  markdownUrlTransform,
  parseDriveFileHref,
  threadImageUrl,
} from "./image-utils"

describe("isLocalImageSrc", () => {
  test("treats file paths, file://, drive://, and /api/drive/ URLs as resolvable", () => {
    for (const src of [
      "/tmp/a.png",
      "~/Desktop/a.png",
      "img/a.png",
      "./a.png",
      "../a.png",
      "file:///tmp/a.png",
      "drive://renders/home.png",
      "/api/drive/cap-1/files/renders/home.png",
    ]) {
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
  test("builds the thread image endpoint URL for local paths", () => {
    expect(threadImageUrl("http://127.0.0.1:8618/", "t 1", "/tmp/a b.png")).toBe(
      "http://127.0.0.1:8618/api/threads/t%201/image?path=%2Ftmp%2Fa+b.png",
    )
    expect(threadImageUrl("", "t1", "img/a.png")).toBe("/api/threads/t1/image?path=img%2Fa.png")
  })

  test("resolves /api/drive/ and drive:// directly to the Drive API endpoint", () => {
    expect(isServerAssetSrc("/api/drive/cap-1/files/renders/home.png")).toBe(true)
    expect(threadImageUrl("http://127.0.0.1:8618/", "t1", "/api/drive/cap-1/files/renders/home.png")).toBe(
      "http://127.0.0.1:8618/api/drive/cap-1/files/renders/home.png",
    )
    expect(threadImageUrl("", "t1", "/api/drive/cap-1/files/renders/home.png?v=2")).toBe(
      "/api/drive/cap-1/files/renders/home.png?v=2",
    )
    expect(threadImageUrl("http://127.0.0.1:8618/", "t1", "drive://renders/my%20shot.png", "cap-1")).toBe(
      "http://127.0.0.1:8618/api/drive/cap-1/files/renders/my%20shot.png",
    )
  })
})

describe("parseDriveFileHref", () => {
  test("extracts captainId and decoded path from Drive links", () => {
    expect(parseDriveFileHref("/api/drive/cap-1/files/renders/shot%2001.png?v=2")).toEqual({
      captainId: "cap-1",
      path: "renders/shot 01.png",
    })
    expect(parseDriveFileHref("https://ton618.example/api/drive/cap-1/files/reports/audit.md")).toEqual({
      captainId: "cap-1",
      path: "reports/audit.md",
    })
    expect(parseDriveFileHref("/api/threads/t1/image?path=a.png")).toBeNull()
  })
})

describe("markdownUrlTransform", () => {
  type HastElement = Parameters<typeof markdownUrlTransform>[2]
  const img: HastElement = { type: "element", tagName: "img", properties: {}, children: [] }
  const a: HastElement = { type: "element", tagName: "a", properties: {}, children: [] }

  test("keeps file:, drive:, and data:image sources on images only", () => {
    expect(markdownUrlTransform("file:///tmp/a.png", "src", img)).toBe("file:///tmp/a.png")
    expect(markdownUrlTransform("drive://renders/a.png", "src", img)).toBe("drive://renders/a.png")
    expect(markdownUrlTransform("data:image/png;base64,AA", "src", img)).toBe("data:image/png;base64,AA")
    expect(markdownUrlTransform("file:///tmp/a.png", "href", a)).toBe("")
    expect(markdownUrlTransform("drive://renders/a.png", "href", a)).toBe("")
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
