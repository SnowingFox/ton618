import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { AnswerAd } from "@ton618/core";
import AnswerAdCard from "./answer-ad-card";
import { AnswerAdSlot } from "./answer-ad-slot";

const AD = {
  adText: "Serverless Postgres that scales to zero.",
  title: "Neon Serverless Postgres",
  brandName: "Neon",
  cta: "Try Neon Free",
  url: "https://neon.example/landing",
  clickUrl: "https://ads.example/click?p=1",
  impUrl: "https://ads.example/ack?p=1",
} as AnswerAd;

describe("the ad under an answer", () => {
  test("is labelled, shows the full copy and links only through the click URL", () => {
    const html = renderToStaticMarkup(<AnswerAdCard ad={AD} />);
    for (const text of ["Sponsored", AD.title!, AD.adText, AD.cta!]) expect(html).toContain(text);
    expect(html).toContain('href="https://ads.example/click?p=1"');
    expect(html).not.toContain("neon.example/landing");
  });
  test("no ad takes no space", () => {
    expect(renderToStaticMarkup(<AnswerAdSlot ad={null} />)).toBe("");
  });
});
