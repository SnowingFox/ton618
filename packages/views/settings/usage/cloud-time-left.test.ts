import { describe, expect, test } from "bun:test";
import type { CloudConfig } from "@ton618/core";
import { cloudTimeLeft, cloudUnits, countingHint } from "./cloud-time-left";

const size = (id: string, label: string, vcpu: number, memoryMb: number) => ({ id, label, vcpu, memoryMb, diskMb: 8192 });
const config = (defaultSize: string) =>
  ({ enabled: true, defaultSize, sizes: [size("small", "Small", 2, 4096), size("xlarge", "XL", 4, 32768)] }) as unknown as CloudConfig;
const free = { usedMinutes: 8, allowedMinutes: 1200, startsAgainAt: "2027-01-01T00:00:00Z" };

describe("Cloud time that is left (TON-455, TON-536)", () => {
  test("a size uses as many units as the server counts (billing.SandboxUnits)", () => {
    for (const [vcpu, mem, want] of [[0, 0, 1], [1, 4096, 1], [2, 4096, 2], [4, 8192, 4], [2, 16384, 4], [1, 4097, 2], [8, 16384, 8]] as const) {
      expect(cloudUnits(vcpu, mem)).toBe(want);
    }
  });
  const card = (remaining: number, total: number) => ({ key: "machine_minutes" as const, unit: "minutes" as const, label: "", remaining, total, fractionLeft: 0, resetsAt: "2027-01-11T00:00:00Z", runsOutFirst: false });
  const period = (usedMinutes?: number) => ({ from: "", to: "", seconds: 0, unitSeconds: 0, freeUnitSeconds: 0, planUnitSeconds: 0, paidUnitSeconds: 0, threads: [], ...(usedMinutes === undefined ? {} : { free: { ...free, usedMinutes } }) });
  test("the hours are those of a sandbox of the default size", () => {
    expect(cloudTimeLeft({ allowances: [], cloudPeriod: period(8) }, config("small"))).toEqual({ value: "9h 56m", low: false, lines: [["Free", "9h 56m of 10h, again Jan 1"]] });
    expect(cloudTimeLeft({ allowances: [], cloudPeriod: period(8) }, config("xlarge")).value).toBe("2h 29m");
    expect(cloudTimeLeft({ allowances: [card(8220, 12_000)], cloudPeriod: period() }, config("small"))).toEqual({ value: "68h 30m", low: false, lines: [["Plan", "68h 30m of 100h, again Jan 11"]] });
  });
  test("after the plan the free time goes on, and only then nothing is left", () => {
    expect(cloudTimeLeft({ allowances: [card(0, 600)], cloudPeriod: period(8) }, config("small"))).toEqual({ value: "9h 56m", low: false, lines: [["Plan", "0h of 5h, again Jan 11"], ["Free", "9h 56m of 10h, again Jan 1"]] });
    expect(cloudTimeLeft({ allowances: [card(0, 600)], cloudPeriod: period(1300) }, config("small"))).toMatchObject({ value: "0h", low: true });
    expect(cloudTimeLeft({ allowances: [card(0, 0)] }, config("small"))).toEqual({ value: "0h", low: false, lines: [["Your plan", "No Cloud time"]] });
  });
  test("little is left from a tenth on", () => {
    expect([1201, 1200].map((left) => cloudTimeLeft({ allowances: [card(left, 12_000)] }, config("small")).low)).toEqual([false, true]);
  });
  test("without a known size: the counted minutes, never hours that nobody gets", () => {
    for (const unknown of [undefined, config("gone")]) expect(cloudTimeLeft({ allowances: [], cloudPeriod: period(8) }, unknown)).toMatchObject({ value: "1,192 min", lines: [["Free", "1,192 min of 1,200 min, again Jan 1"]] });
  });
  test("what a minute is, with the default size as the example", () => {
    expect(countingHint(config("small"))).toBe("1 minute = 1 vCPU or 4 GB for a minute, whichever is more. A small sandbox (2 vCPU, 4 GB) uses 2.");
    expect(countingHint(config("xlarge"))).toBe("1 minute = 1 vCPU or 4 GB for a minute, whichever is more. An XL sandbox (4 vCPU, 32 GB) uses 8.");
    expect(countingHint(undefined)).toBe("1 minute = 1 vCPU or 4 GB for a minute, whichever is more.");
  });
});
