import { describe, expect, test } from "bun:test";
import { fixtureE2BCapabilities, fixtureFsOnlyCapabilities } from "@ton618/core/fixtures/cloud";
import {
  formatCapabilityDetails,
  formatCapabilitySummary,
} from "./cloud-providers-page";

describe("cloud provider capabilities line (UI-REVIEW B)", () => {
  test("formats enabled capabilities as one quiet dot-separated text line", () => {
    expect(formatCapabilitySummary(fixtureE2BCapabilities)).toBe(
      "PTY · Desktop · Ports · Snapshots · Pause · Metrics · Logs",
    );
    expect(formatCapabilityDetails(fixtureE2BCapabilities)).toBe(
      "PTY · Desktop :6080 · Ports · Snapshots (mem) · Pause (mem) · Metrics · Logs · microvm",
    );
  });

  test("omits disabled capabilities instead of printing negative chips", () => {
    expect(formatCapabilitySummary(fixtureFsOnlyCapabilities)).toBe(
      "PTY · Ports · Snapshots · Pause · Logs",
    );
    expect(formatCapabilityDetails(fixtureFsOnlyCapabilities)).toBe(
      "PTY · Ports · Snapshots · Pause (fs) · Logs · container",
    );
  });

  test("handles bare local provider with no interactive capabilities or isolation", () => {
    const bare = {
      id: "fake",
      label: "Local test sandbox",
      available: true,
      isolation: "none" as const,
      pause: true,
      memoryPause: false,
      snapshots: true,
      memorySnapshot: false,
      metrics: false,
      logs: false,
      pty: false,
      desktop: false,
      ports: false,
    };
    expect(formatCapabilitySummary(bare)).toBe("Snapshots · Pause");
    expect(formatCapabilityDetails(bare)).toBe("Snapshots · Pause (fs)");
  });
});
