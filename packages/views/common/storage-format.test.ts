import { describe, expect, test } from "bun:test";
import {
  formatStorageProvider,
  formatStorageTarget,
  resolveStorageDisplay,
} from "./storage-format";

describe("storage-format", () => {
  test("formats provider names cleanly", () => {
    expect(formatStorageProvider("local", "local")).toBe("Local filesystem");
    expect(formatStorageProvider("r2", "s3")).toBe("Cloudflare R2");
    expect(formatStorageProvider("s3", "s3")).toBe("AWS S3");
    expect(formatStorageProvider("s3-compatible", "s3")).toBe("S3-compatible");
    expect(formatStorageProvider("", "s3")).toBe("S3-compatible");
  });

  test("formats S3 and local targets", () => {
    expect(
      formatStorageTarget({
        configured: true,
        ok: true,
        driver: "s3",
        provider: "r2",
        bucket: "ton618-prod",
        prefix: "blobs",
        region: "auto",
        presignable: true,
        presignRedirect: false,
        latencyMs: 38,
      }),
    ).toBe("ton618-prod/blobs · auto");

    expect(
      formatStorageTarget({
        configured: true,
        ok: true,
        driver: "local",
        provider: "local",
        root: "/var/lib/ton618/blobs",
        presignable: false,
        presignRedirect: false,
        latencyMs: 1,
      }),
    ).toBe("/var/lib/ton618/blobs");
  });

  test("falls back from admin status to public health summary", () => {
    const fromHealth = resolveStorageDisplay(null, {
      ok: true,
      driver: "s3",
      provider: "r2",
      presignable: true,
      latencyMs: 22,
    });
    expect(fromHealth).toEqual({
      known: true,
      ok: true,
      providerLabel: "Cloudflare R2",
      driver: "s3",
      target: "",
      latencyMs: 22,
      error: undefined,
    });
  });
});
