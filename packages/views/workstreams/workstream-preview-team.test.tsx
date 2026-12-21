import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { WorkstreamPreviewCanvas } from "./workstream-preview-canvas";
import {
  NEW_WORKSTREAM_DIALOG_FRAME,
  NEW_WORKSTREAM_FORM_COLUMN,
  NEW_WORKSTREAM_FORM_LAYOUT,
  PREVIEW_VISIBILITY_FALLBACK,
  WORKSTREAM_SEAT_PITCH,
  workstreamSeatOffsets,
  workstreamTeamSeats,
  type WorkstreamPreviewPerson,
} from "./workstream-preview-model";

const ANA = { id: "u-ana", name: "Ana Ruiz", avatarUrl: "https://example.org/ana.png" };
const BEN = { id: "u-ben", name: "Ben Okafor" };
const CORA = { id: "u-cora", name: "Cora Singh" };
const DEV = { id: "u-dev", name: "Dev Patel" };
const EVA = { id: "u-eva", name: "Eva Moss" };

function renderCanvas(people: readonly WorkstreamPreviewPerson[]): string {
  return renderToStaticMarkup(
    <WorkstreamPreviewCanvas
      name="Release Ops"
      avatar={{ kind: "pixel", value: "cat", background: "oklch(30% 0.004 286)" }}
      seed="release-ops"
      people={people}
      visibility="private"
      runtimeLabel="Cloud"
      runtimeKind="cloud"
    />,
  );
}

const count = (html: string, slot: string) => html.split(`data-slot="${slot}"`).length - 1;

describe("New Workstream preview team (TON-339)", () => {
  test("a lone creator still reads as a team: one real person plus two open seats", () => {
    const { seats, overflow } = workstreamTeamSeats([ANA]);
    expect(seats.map((seat) => seat.kind)).toEqual(["person", "open", "open"]);
    expect(overflow).toBe(0);

    const html = renderCanvas([ANA]);
    expect(count(html, "workstream-preview-person")).toBe(1);
    expect(count(html, "workstream-preview-open-seat")).toBe(2);
    expect(html).toContain('src="https://example.org/ana.png"');
  });

  test("invited people fill the seats in order, then overflow is counted", () => {
    expect(workstreamTeamSeats([ANA, BEN]).seats.map((seat) => seat.id)).toEqual(["u-ana", "u-ben", "open-2"]);

    const three = renderCanvas([ANA, BEN, CORA]);
    expect(count(three, "workstream-preview-person")).toBe(3);
    expect(count(three, "workstream-preview-open-seat")).toBe(0);
    expect(three).not.toContain("+0");

    const five = workstreamTeamSeats([ANA, BEN, CORA, DEV, EVA]);
    expect(five.seats.map((seat) => seat.id)).toEqual(["u-ana", "u-ben", "u-cora"]);
    expect(five.overflow).toBe(2);
    expect(renderCanvas([ANA, BEN, CORA, DEV, EVA])).toContain("+2");
  });

  test("a person listed twice takes one seat", () => {
    const { seats, overflow } = workstreamTeamSeats([ANA, ANA, BEN]);
    expect(seats.map((seat) => seat.id)).toEqual(["u-ana", "u-ben", "open-2"]);
    expect(overflow).toBe(0);
  });

  test("every seat sends a packet into the node on the crew slot pitch, still without motion", () => {
    expect(workstreamSeatOffsets()).toEqual([-WORKSTREAM_SEAT_PITCH, 0, WORKSTREAM_SEAT_PITCH]);
    const html = renderCanvas([ANA]);
    expect(html.match(/class="ws-gather"/g)).toHaveLength(3);
    expect(html.match(/class="ws-distribute"/g)).toHaveLength(3);
    expect(html.match(/class="ws-task"/g)).toHaveLength(3);
    // Motion lives only inside the no-preference query, so reduced motion gets the still diagram.
    const css = html.match(/<style[^>]*>([\s\S]*?)<\/style>/)?.[1]?.trim() ?? "";
    expect(css.startsWith("@media (prefers-reduced-motion: no-preference) {")).toBe(true);
    expect(css.indexOf("@media", 1)).toBe(-1);
    expect(css).toContain(".ws-gather { animation: ws-gather");
  });

  test("phones and narrow windows hide the preview; the form fills the dialog", () => {
    const html = renderCanvas([ANA, BEN, CORA]);
    const preview = html.match(/data-slot="workstream-preview"[^>]*class="([^"]+)"/)?.[1] ?? "";
    const classes = preview.split(/\s+/);
    // Hidden by default (390px phones and anything under md), shown as a column from md up.
    expect(classes).toContain("hidden");
    expect(classes).toContain("md:flex");
    expect(classes.some((c) => /^(sm|max-sm|max-md):(flex|block|grid)$/.test(c))).toBe(false);

    const frame = NEW_WORKSTREAM_DIALOG_FRAME.split(/\s+/);
    expect(frame).toContain("max-sm:flex-col");
    expect(frame).toContain("sm:max-w-[490px]");
    expect(frame).toContain("md:max-w-[826px]");
    // The People header carries the visibility label whenever the preview is hidden.
    expect(PREVIEW_VISIBILITY_FALLBACK).toBe("md:sr-only");
  });

  test("between 768 and 826px the preview gives up width, never the form", () => {
    const preview = renderCanvas([ANA]).match(/data-slot="workstream-preview"[^>]*class="([^"]+)"/)?.[1] ?? "";
    const previewClasses = preview.split(/\s+/);
    // Up to 336px, may shrink (no shrink-0) and below its content (min-w-0).
    expect(previewClasses).toContain("w-[336px]");
    expect(previewClasses).toContain("min-w-0");
    expect(previewClasses).not.toContain("shrink-0");

    // The form column starts at 488px and never shrinks from md up.
    const column = NEW_WORKSTREAM_FORM_COLUMN.split(/\s+/);
    expect(column).toContain("md:basis-[488px]");
    expect(column).toContain("md:shrink-0");
    expect(column).not.toContain("md:min-w-[488px]");
    // 336px preview + 488px form + hairline borders fit the 826px dialog.
    expect(336 + 488).toBeLessThanOrEqual(826 - 1);
  });

  test("short landscape screens cap the dialog height so the footer stays reachable", () => {
    for (const layout of [NEW_WORKSTREAM_DIALOG_FRAME, NEW_WORKSTREAM_FORM_LAYOUT]) {
      const classes = layout.split(/\s+/);
      expect(classes).toContain("min-h-[min(470px,85dvh)]");
      expect(classes).toContain("max-h-[85dvh]");
      expect(classes).not.toContain("min-h-[470px]");
    }
  });

  test("a long machine name stays inside the preview", () => {
    const html = renderToStaticMarkup(
      <WorkstreamPreviewCanvas
        name="Release Ops"
        avatar={{ kind: "pixel", value: "cat", background: "oklch(30% 0.004 286)" }}
        seed="release-ops"
        people={[ANA]}
        visibility="private"
        runtimeLabel={"x".repeat(80)}
        runtimeKind="device"
      />,
    );
    const caption = html.match(/<span class="([^"]+)">crew on /)?.[1] ?? "";
    expect(caption.split(/\s+/)).toEqual(expect.arrayContaining(["truncate", "max-w-[calc(100%-2rem)]"]));
  });
});
