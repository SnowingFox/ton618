import { describe, expect, test } from "bun:test";
import { deviceAwareErrorMessage, isDeviceOfflineError } from "./device-offline-notice";

describe("isDeviceOfflineError", () => {
  test("matches the offline codes", () => {
    expect(isDeviceOfflineError({ code: "node_unavailable", message: "x" })).toBe(true);
    expect(isDeviceOfflineError({ code: "node_offline", message: "x" })).toBe(true);
  });
  test("matches old and new server messages", () => {
    expect(isDeviceOfflineError("host node is offline")).toBe(true);
    expect(isDeviceOfflineError(new Error("Your device is offline"))).toBe(true);
    expect(isDeviceOfflineError("node local-node-abc is not connected")).toBe(true);
  });
  test("ignores other errors", () => {
    expect(isDeviceOfflineError(undefined)).toBe(false);
    expect(isDeviceOfflineError("")).toBe(false);
    expect(isDeviceOfflineError({ code: "github_error", message: "Not Found" })).toBe(false);
  });
  test("deviceAwareErrorMessage rewrites only offline errors", () => {
    expect(deviceAwareErrorMessage("host node is offline")).toBe("Your device is offline.");
    expect(deviceAwareErrorMessage(new Error("boom"))).toBe("boom");
  });
});
