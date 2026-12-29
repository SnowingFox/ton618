import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";
import { BILLING_PLANS, machineMinutesPerMinute, sandboxesAtOnce } from "./billing-plans";

const byId = (id: string) => BILLING_PLANS.find((p) => p.id === id)!;

describe("plans", () => {
  it("sandboxes at once follow from the memory of the plan", () => {
    const row = (vcpu: number, gb: number) => ["free", "lite", "pro", "max"].map((id) => sandboxesAtOnce(byId(id), vcpu, gb));
    assert.deepEqual(row(2, 4), [2, 4, 16, 32]);
    assert.deepEqual(row(2, 8), [1, 2, 8, 16]);
    assert.deepEqual(row(4, 16), [0, 1, 4, 8]);
    assert.deepEqual(row(8, 32), [0, 0, 2, 4]);
    assert.deepEqual(row(8, 64), [0, 0, 0, 2]);
  });

  it("the minutes are 100, 500 and 1,000 hours of a sandbox with 2 vCPU and 8 GB", () => {
    const perMinute = machineMinutesPerMinute(2, 8);
    assert.deepEqual(["free", "lite", "pro", "max"].map((id) => byId(id).includedMachineMinutes / perMinute / 60), [0, 100, 500, 1000]);
  });

  it("are what the database gets", () => {
    const sql = readFileSync(new URL("../../../server/internal/db/migrations/144_plans_per_workspace.sql", import.meta.url), "utf8");
    for (const p of BILLING_PLANS) {
      const row = [`'${p.id}'`, p.monthlyPriceMicros, p.includedMachineMinutes, p.includedModelMicros, p.memoryCapGb, `'${p.maxSize}'`, p.maxVcpu, p.maxMemoryGb, p.driveGb, p.snapshotGb];
      assert.ok(sql.replace(/\s+/g, " ").includes(`(${row.join(", ")})`), p.id);
    }
  });
});
