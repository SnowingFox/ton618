import { describe, expect, test } from "bun:test";
import { fixtureE2BCapabilities, fixtureFsOnlyCapabilities } from "@ton618/core/fixtures/cloud";
import { buildCapabilityChips } from "./cloud-providers-page";

describe("buildCapabilityChips", () => {
  test("lists interactive PTY/Desktop/Ports chips first with desktop port when enabled", () => {
    const chips = buildCapabilityChips(fixtureE2BCapabilities);
    expect(chips.slice(0, 3)).toEqual([
      { key: "pty", label: "PTY", kind: "interactive", enabled: true },
      { key: "desktop", label: "Desktop :6080", kind: "interactive", enabled: true },
      { key: "ports", label: "Ports", kind: "interactive", enabled: true },
    ]);
    expect(chips.map((c) => c.label)).toContain("Snapshots (mem)");
    expect(chips.map((c) => c.label)).toContain("Pause (mem)");
    expect(chips.map((c) => c.label)).toContain("microvm");
  });

  test("marks missing desktop capability clearly while keeping enabled PTY and Ports", () => {
    const chips = buildCapabilityChips(fixtureFsOnlyCapabilities);
    expect(chips.slice(0, 3)).toEqual([
      { key: "pty", label: "PTY", kind: "interactive", enabled: true },
      { key: "desktop", label: "No desktop", kind: "interactive", enabled: false },
      { key: "ports", label: "Ports", kind: "interactive", enabled: true },
    ]);
    expect(chips.map((c) => c.label)).toContain("Pause (fs)");
    expect(chips.map((c) => c.label)).toContain("container");
    expect(chips.map((c) => c.label)).not.toContain("Metrics");
  });

  test("handles bare local provider with no interactive capabilities or isolation", () => {
    const chips = buildCapabilityChips({
      id: "fake",
      label: "Local test sandbox",
      available: true,
      isolation: "none",
      pause: true,
      memoryPause: false,
      snapshots: true,
      memorySnapshot: false,
      metrics: false,
      logs: false,
      pty: false,
      desktop: false,
      ports: false,
    });
    expect(chips.slice(0, 3)).toEqual([
      { key: "pty", label: "No PTY", kind: "interactive", enabled: false },
      { key: "desktop", label: "No desktop", kind: "interactive", enabled: false },
      { key: "ports", label: "No ports", kind: "interactive", enabled: false },
    ]);
    expect(chips.map((c) => c.key)).not.toContain("isolation");
  });
});
