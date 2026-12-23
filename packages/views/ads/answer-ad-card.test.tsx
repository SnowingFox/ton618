import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, createMemoryStorage, type AnswerAd, type PlatformAdapter } from "@ton618/core";
import { AnswerAdCard, AnswerAdSample } from "./answer-ad-card";

const loads = /<(img|script|iframe|link|video|source)\b|url\((?!#)/;
const links = (html: string) => [...html.matchAll(/<a href="([^"]+)"[^>]*rel="([^"]+)"/g)].map((m) => [m[1], m[2]]);

describe("the sample ad", () => {
  const html = renderToStaticMarkup(<AnswerAdSample />);
  test("says that it is a sample and loads nothing", () => {
    expect(html).toContain("Sample ad");
    expect(html).not.toMatch(loads);
    expect(links(html)).toEqual([["/privacy#ads", "noopener"], ["https://docs-ton618.ai-skills.sh/docs", "noopener noreferrer"]]);
  });
});

describe("a real ad", () => {
  const ad: AnswerAd = { brand: "Brand", title: "<b>Title</b>", text: "Text <script>x</script>", cta: "Go", href: "https://api.trygravity.ai/track/click?p=1", view: "sealed-token" };
  const platform = { isDesktop: false, os: "web", apiBaseUrl: "https://example.test", wsBaseUrl: "wss://example.test", openExternal: () => undefined } as PlatformAdapter;
  const html = renderToStaticMarkup(
    <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} storage={createMemoryStorage()} autoConnectWorkspaceEvents={false}>
      <AnswerAdCard ad={ad} />
    </CoreProvider>,
  );
  test("is labelled, explained, plain text, and loads nothing", () => {
    expect(html).toContain('aria-label="Ad"');
    expect(html).toContain(">Ad</span>");
    expect(html).toContain("Sponsored by Brand");
    expect(links(html)[0]).toEqual(["/privacy#ads", "noopener"]);
    expect(html).toContain("Why this ad?");
    expect(html).toContain("&lt;b&gt;Title&lt;/b&gt;");
    expect(html).not.toMatch(loads);
    expect(html).not.toContain("sealed-token");
  });
  test("its link is marked as an ad and passes nothing on", () => {
    expect(links(html)[1]).toEqual([ad.href, "noopener noreferrer nofollow sponsored"]);
  });
});
