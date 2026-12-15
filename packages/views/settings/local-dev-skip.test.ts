import { describe, expect, test } from "bun:test";
import { isLoopbackUrl } from "./local-dev-skip";

describe("isLoopbackUrl", () => {
  test("only servers on this computer count", () => {
    expect(isLoopbackUrl("http://127.0.0.1:8692")).toBe(true);
    expect(isLoopbackUrl("http://localhost:8618")).toBe(true);
    expect(isLoopbackUrl("http://[::1]:8618")).toBe(true);
    expect(isLoopbackUrl("https://ton618.ai-skills.sh")).toBe(false);
    expect(isLoopbackUrl("http://10.0.0.5:8618")).toBe(false);
    expect(isLoopbackUrl("http://127.0.0.1.evil.example")).toBe(false);
    expect(isLoopbackUrl("")).toBe(false);
    expect(isLoopbackUrl(undefined)).toBe(false);
  });
});
