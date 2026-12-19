import { describe, expect, test } from "bun:test";
import type { ContextCategory } from "@galaxia/core";
import {
  formatCompactTokenCount,
  formatContextPercent,
  getCategorySwatchClass,
  partitionContextCategories,
} from "./context-usage-popover";

describe("context usage formatting & partitioning", () => {
  test("formats compact token counts cleanly", () => {
    expect(formatCompactTokenCount(60_900)).toBe("60.9K");
    expect(formatCompactTokenCount(1_000_000)).toBe("1M");
    expect(formatCompactTokenCount(200_000)).toBe("200K");
    expect(formatCompactTokenCount(512)).toBe("512");
  });

  test("formats percentages cleanly including tiny non-zero usage", () => {
    expect(formatContextPercent(6.09, 60_900)).toBe("6%");
    expect(formatContextPercent(0.4, 4_000)).toBe("<1%");
    expect(formatContextPercent(0, 0)).toBe("0%");
  });

  test("separates used rows from deferred/buffer/free rows", () => {
    const categories: ContextCategory[] = [
      { id: "system_prompt", label: "System prompt", tokens: 4_000, kind: "used" },
      { id: "messages", label: "Messages", tokens: 56_900, kind: "used" },
      { id: "autocompact_buffer", label: "Autocompact buffer", tokens: 33_000, kind: "buffer" },
      { id: "free_space", label: "Free space", tokens: 906_100, kind: "free" },
    ];
    const parts = partitionContextCategories(categories);
    expect(parts.used.map((c) => c.id)).toEqual(["system_prompt", "messages"]);
    expect(parts.muted.map((c) => c.id)).toEqual(["autocompact_buffer", "free_space"]);
    expect(parts.buffer?.id).toBe("autocompact_buffer");
  });

  test("uses restrained greys & warm earthy tones with no blue/indigo/cyan", () => {
    const ids = [
      "messages",
      "system_prompt",
      "system_tools",
      "mcp_tools",
      "memory_files",
      "skills",
      "subagents",
      "summary",
      "custom_extra",
    ];
    for (let i = 0; i < ids.length; i += 1) {
      const swatch = getCategorySwatchClass(
        { id: ids[i]!, label: ids[i]!, tokens: 1000, kind: "used" },
        i,
      );
      expect(swatch).not.toMatch(/blue|indigo|cyan|sky/i);
    }
  });
});
