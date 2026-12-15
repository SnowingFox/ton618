import { describe, expect, test } from "bun:test";
import { isDeviceTarget } from "../devboxes/devbox-utils";
import { INSTALL_COMMAND, normalizePairCode } from "./devices-section";

describe("Add a device", () => {
  test("the install line is the public one-liner", () => {
    expect(INSTALL_COMMAND).toBe("curl -fsSL https://ton618.ai-skills.sh/install.sh | sh");
  });

  test("pair codes match case-insensitively, with or without the dash", () => {
    expect(normalizePairCode("abcd-2345")).toBe("ABCD2345");
    expect(normalizePairCode("ABCD2345")).toBe("ABCD2345");
    expect(normalizePairCode(" abcd 2345 ")).toBe("ABCD2345");
    expect(normalizePairCode(null)).toBe("");
  });

  test("a device target is tgt-<node id> and never a cloud machine's", () => {
    expect(isDeviceTarget({ id: "tgt-device-1a2b3c4d", nodeId: "device-1a2b3c4d" })).toBe(true);
    expect(isDeviceTarget({ id: "local-target", nodeId: "local-node" })).toBe(false);
    expect(
      isDeviceTarget({ id: "tgt-device-1a2b3c4d", nodeId: "device-1a2b3c4d", machineId: "m1" }),
    ).toBe(false);
  });
});
