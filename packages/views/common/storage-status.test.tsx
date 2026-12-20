import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { StorageStatusIndicator } from "./storage-status";

describe("StorageStatusIndicator (UI-REVIEW B rows 58 & 61)", () => {
  test("renders Healthy as muted text + small dot without green text or badge fill", () => {
    const html = renderToStaticMarkup(<StorageStatusIndicator known ok latencyMs={4} />);
    expect(html).toContain("Healthy");
    expect(html).toContain("4ms");
    expect(html).toContain("text-muted-foreground-2");
    expect(html).toContain("bg-success/75");
    expect(html).toContain("rounded-full");
    expect(html).not.toContain("text-success");
    expect(html).not.toContain("bg-success/15");
  });

  test("renders Degraded as muted text + small muted error dot without saturated red text", () => {
    const html = renderToStaticMarkup(<StorageStatusIndicator known ok={false} />);
    expect(html).toContain("Degraded");
    expect(html).toContain("text-muted-foreground-2");
    expect(html).toContain("bg-destructive/65");
    expect(html).not.toContain("text-destructive");
    expect(html).not.toContain("bg-destructive-soft");
  });

  test("renders Unconfigured calmly", () => {
    const html = renderToStaticMarkup(<StorageStatusIndicator known={false} ok={false} />);
    expect(html).toContain("Unconfigured");
    expect(html).toContain("bg-muted-foreground-3");
  });
});
