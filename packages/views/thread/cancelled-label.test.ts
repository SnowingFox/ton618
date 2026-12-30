import { describe, expect, test } from "bun:test";
import { cancelledLabel } from "./cancelled-label";

const says = (turn: Partial<Parameters<typeof cancelledLabel>[0]>) => cancelledLabel({ userMessage: "do it", ...turn });

describe("a stopped message says whether the agent knows of it (TON-635)", () => {
  test("read, or of an older server", () => {
    expect(says({ delivery: "delivered" })).toBe("Cancelled");
    expect(says({})).toBe("Cancelled");
  });
  test("unread, it comes with the next message", () => {
    expect(says({ delivery: "pending" })).toContain("goes along with the next message");
    expect(says({ delivery: "pending", source: { kind: "thread" } })).toContain("goes along");
  });
  test("a command and a schedule don't come again", () => {
    expect(says({ delivery: "pending", userMessage: "/compact" })).toBe("Cancelled");
    expect(says({ delivery: "pending", source: { kind: "automation" } })).toBe("Cancelled");
  });
  test("back in the composer", () => {
    expect(says({ delivery: "withdrawn" })).toBe("Cancelled · back in the composer");
  });
});
