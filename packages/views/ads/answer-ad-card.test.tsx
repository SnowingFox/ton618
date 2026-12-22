import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { AnswerAdSample } from "./answer-ad-card";

describe("the sample ad", () => {
  const html = renderToStaticMarkup(<AnswerAdSample />);
  test("says that it is a sample and that nothing was sent", () => {
    expect(html).toContain("Sample ad");
    expect(html).toContain("Nothing about you or your message was sent.");
  });
  test("loads nothing: its only address is the docs link", () => {
    expect(html).not.toMatch(/<(img|script|iframe|link|video|source)\b|url\((?!#)/);
    expect(html.match(/https?:\/\/[^"]+/g)?.filter((u) => !u.includes("www.w3.org"))).toEqual(["https://docs-ton618.ai-skills.sh/docs"]);
  });
});
