import { describe, expect, test } from "bun:test";
import { useComposerStore } from "@galaxia/core";
import { applyDraftParam } from "./use-draft-param";

describe("?draft= (outcome Edit in chat, review #13)", () => {
  test("seeds the composer once and drops the param", () => {
    useComposerStore.getState().clearDraft("th-1");
    let params = new URLSearchParams("draft=About+OC-3+%28CI+p90%29%3A+&tab=x");
    let replaced: boolean | undefined;
    const set = (fn: (p: URLSearchParams) => URLSearchParams, opts?: { replace?: boolean }) => {
      params = fn(params);
      replaced = opts?.replace;
    };
    expect(applyDraftParam("th-1", params, set)).toBe(true);
    expect(useComposerStore.getState().draftsByThread["th-1"]).toBe("About OC-3 (CI p90): ");
    expect(params.get("draft")).toBeNull();
    expect(params.get("tab")).toBe("x");
    expect(replaced).toBe(true);
    // Already consumed: nothing happens again.
    expect(applyDraftParam("th-1", params, set)).toBe(false);
  });

  test("keeps what the user already typed", () => {
    useComposerStore.getState().setDraft("th-2", "half a thought");
    const params = new URLSearchParams("draft=Adjust+OC-3");
    applyDraftParam("th-2", params, () => {});
    const draft = useComposerStore.getState().draftsByThread["th-2"] ?? "";
    expect(draft).toContain("Adjust OC-3");
    expect(draft).toContain("half a thought");
  });
});
