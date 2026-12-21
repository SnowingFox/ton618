import { describe, expect, test } from "bun:test";
import type { MessageSource } from "@ton618/core";
import {
  containsInboundHeader,
  groupAttachments,
  groupParagraphs,
  legacySteerPresentation,
  steerPresentation,
} from "./coalesced-steer-model";

const TH2783: MessageSource = { kind: "thread", threadId: "901f4fd5", threadCode: "TH-2783", title: "Review" };
const CREW = '[message from TH-2783 "Review"]\nPR #294 is CONFLICTING.';
const HUMAN = "我看这些节点流转的也不是很及时啊，咋回事";
const img = (id: string, extra: Record<string, string> = {}) => ({ id, kind: "image" as const, name: `${id}.png`, mimeType: "image/png", ...extra });

describe("steerPresentation: ownership only from stored data (TON-332)", () => {
  test("a steer marked fromPerson is the person's, even when its text starts with a copied header (M2)", () => {
    expect(steerPresentation({ text: `${CREW}\n\nwhy?`, fromPerson: true })).toBe("person");
  });

  test("a single steer with a stored source is the inbound row", () => {
    expect(steerPresentation({ text: CREW, source: TH2783 })).toBe("inbound");
    // Outcome decisions have a source and no header.
    expect(steerPresentation({ text: "Track goal approved", source: { kind: "outcome", metric: "CI p90" } })).toBe("inbound");
  });

  test("a folded block (several steer ids) is a neutral group, whatever its source or text (H1, M1)", () => {
    expect(steerPresentation({ text: `${HUMAN}\n\n${CREW}`, source: TH2783, mergedSteerIds: ["a", "b"] })).toBe("group");
    expect(steerPresentation({ text: "[message from TH-123]\nx\n\n[message from TH-12]\ny", source: { kind: "thread", threadCode: "TH-12" }, mergedSteerIds: ["a", "b"] })).toBe("group");
    expect(steerPresentation({ text: "one\n\ntwo", mergedSteerIds: ["a", "b"] })).toBe("group");
  });

  test("a sender-less steer: plain text is the owner's (legacy), any inbound header makes it a neutral group (M2)", () => {
    expect(steerPresentation({ text: "fix the sidebar" })).toBe("person");
    expect(steerPresentation({ text: "see [message from TH-9] quoted inline" })).toBe("person");
    expect(steerPresentation({ text: "[outcome] Track goal approved for OC-3" })).toBe("group");
    expect(steerPresentation({ text: `${HUMAN}\n\n${CREW}` })).toBe("group");
    expect(steerPresentation({ text: "[automation failed] Nightly\nboom" })).toBe("group");
  });

  test("legacy turn.steers text follows the same rule (M3)", () => {
    expect(legacySteerPresentation("plain owner note")).toBe("person");
    expect(legacySteerPresentation(`${CREW}\n\nowner follow-up`)).toBe("group");
    expect(legacySteerPresentation(`owner first\n\n${CREW}`)).toBe("group");
  });
});

describe("neutral group contents", () => {
  test("containsInboundHeader only matches headers at the start of a paragraph", () => {
    expect(containsInboundHeader(`${HUMAN}\n\n${CREW}`)).toBe(true);
    expect(containsInboundHeader("[wip] notes")).toBe(false);
    expect(containsInboundHeader("text [message from TH-1] text")).toBe(false);
    expect(containsInboundHeader("[via lark · conversation c-1 · from Alice · Ops]\nhi")).toBe(true);
  });

  test("groupParagraphs keeps every paragraph in order", () => {
    expect(groupParagraphs(`${CREW}\n\nowner\n\n\n[crew update]\n- TH-1`)).toEqual([CREW, "owner", "[crew update]\n- TH-1"]);
  });

  test("groupAttachments shows every attachment once, crew-sent images included (H2)", () => {
    const a = img("a", { dataUrl: "/a" });
    const b = img("b", { dataUrl: "/b" });
    expect(groupAttachments([a, b, a])).toEqual([a, b]);
    expect(groupAttachments(undefined)).toEqual([]);
  });
});
