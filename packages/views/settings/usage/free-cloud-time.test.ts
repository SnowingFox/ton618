import { describe, expect, test } from "bun:test";
import type { CloudConfig } from "@ton618/core";
import { cloudUnits, countingHint, freeCloudTime, freeHoursHint } from "./free-cloud-time";

const size = (id: string, label: string, vcpu: number, memoryMb: number) => ({ id, label, vcpu, memoryMb, diskMb: 8192 });
const config = (defaultSize: string) =>
  ({ enabled: true, defaultSize, sizes: [size("small", "Small", 2, 4096), size("xlarge", "XL", 4, 32768)] }) as unknown as CloudConfig;
const free = { usedMinutes: 8, allowedMinutes: 1200, startsAgainAt: "2027-01-01T00:00:00Z" };

describe("free Cloud time (TON-455)", () => {
  test("a size uses as many units as the server counts (billing.SandboxUnits)", () => {
    for (const [vcpu, mem, want] of [[0, 0, 1], [1, 4096, 1], [2, 4096, 2], [4, 8192, 4], [2, 16384, 4], [1, 4097, 2], [8, 16384, 8]] as const) {
      expect(cloudUnits(vcpu, mem)).toBe(want);
    }
  });
  test("the hours are those of a sandbox of the default size", () => {
    expect(freeCloudTime(free, config("small"))).toEqual({ left: "9.9", total: "10", unit: "hours", size: "small sandbox", sizeLabel: "small" });
    expect(freeCloudTime(free, config("xlarge"))).toEqual({ left: "2.5", total: "2.5", unit: "hours", size: "XL sandbox", sizeLabel: "XL" });
    expect(freeCloudTime({ ...free, usedMinutes: 1300 }, config("small")).left).toBe("0");
    expect(freeCloudTime({ ...free, usedMinutes: 1195 }, config("small")).left).toBe("<0.1"); // a sandbox still starts
  });
  test("without a known size: the counted minutes, never hours that nobody gets", () => {
    const minutes = { left: "1,192", total: "1,200", unit: "minutes" as const };
    expect(freeCloudTime(free, undefined)).toEqual(minutes);
    expect(freeCloudTime(free, config("gone"))).toEqual(minutes);
  });
  test("what a minute is, with the default size as the example", () => {
    expect(countingHint(config("small"))).toBe("1 minute = 1 vCPU or 4 GB for a minute, whichever is more. A small sandbox (2 vCPU, 4 GB) uses 2.");
    expect(countingHint(config("xlarge"))).toBe("1 minute = 1 vCPU or 4 GB for a minute, whichever is more. An XL sandbox (4 vCPU, 32 GB) uses 8.");
    expect(countingHint(undefined)).toBe("1 minute = 1 vCPU or 4 GB for a minute, whichever is more.");
    expect(freeHoursHint(config("xlarge"))).toBe("The hours an XL sandbox can run. 1 minute = 1 vCPU or 4 GB for a minute, whichever is more. An XL sandbox (4 vCPU, 32 GB) uses 8.");
    expect(freeHoursHint(undefined)).toBeUndefined();
  });
});
