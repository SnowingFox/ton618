import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer } from "node:http";
import { createConnection } from "node:net";
import { tmpdir } from "node:os";
import path from "node:path";

// TON-515: the built site (`next start`) in front of a stand-in for ton618-server. It needs a build of
// the present code: `cd apps/site && bun run build`. Without one the tests are skipped.

const SITE = path.resolve(import.meta.dir, "../apps/site");
const built = existsSync(path.join(SITE, ".next/BUILD_ID"));
const os = process.platform === "darwin" ? "darwin" : "linux";
const asset = `ton618-daemon-${os}-${process.arch === "arm64" ? "arm64" : "amd64"}`;
const daemon = Buffer.concat([Buffer.from('#!/bin/sh\n[ "$1" = version ] && echo "ton618-daemon v9.9.9"\nexit 0\n'), Buffer.alloc(12_000_000, "# padding\n")]);
const sums = `${createHash("sha256").update(daemon).digest("hex")}  ${asset}\n`;
const script = readFileSync(path.join(SITE, "public/install.sh"), "utf8");

const asked = [];
const files = createServer((request, response) => {
  asked.push({ url: request.url, headers: request.headers });
  if (request.url === "/install.sh") {
    response.writeHead(200, { "content-type": "text/x-shellscript; charset=utf-8" });
    return response.end(script.replace(/^# @server-defaults@.*$/m, `: "\${TON618_DOWNLOAD_BASE:=${site.on}/downloads/daemon}"`));
  }
  if (request.url === "/downloads/daemon/cut") {
    response.writeHead(200, { "content-type": "application/octet-stream", "content-length": "1000000" });
    response.write(Buffer.alloc(1000));
    return setTimeout(() => response.destroy(), 100);
  }
  const body = { [`/downloads/daemon/${asset}`]: daemon, "/downloads/daemon/ton618-daemon-checksums.txt": Buffer.from(sums) }[request.url];
  if (!body) return response.writeHead(404, { "content-type": "text/plain" }).end("404 page not found\n");
  const type = request.url.endsWith(".txt") ? "text/plain; charset=utf-8" : "application/octet-stream";
  const range = /^bytes=(\d+)-(\d+)$/.exec(request.headers.range ?? "");
  const part = range ? body.subarray(Number(range[1]), Number(range[2]) + 1) : body;
  response.writeHead(range ? 206 : 200, {
    "content-type": type, "content-length": part.length, "accept-ranges": "bytes", "cache-control": "public, max-age=3600", "set-cookie": "a=b",
    ...(range && { "content-range": `bytes ${range[1]}-${range[2]}/${body.length}` }),
  });
  response.end(request.method === "HEAD" ? undefined : part);
});

const site = {};
const started = [];
async function freePort() {
  const probe = createServer();
  await new Promise((done) => probe.listen(0, "127.0.0.1", done));
  const { port } = probe.address();
  await new Promise((done) => probe.close(done));
  return port;
}
async function start(filesServer) {
  const port = await freePort();
  const { TON618_FILES_SERVER_URL: _a, TON618_SERVER_URL: _b, ...env } = process.env;
  const child = spawn("node", ["node_modules/next/dist/bin/next", "start", "--hostname", "127.0.0.1", "--port", String(port)], {
    cwd: SITE, stdio: "ignore", env: { ...env, NODE_ENV: "production", NEXT_TELEMETRY_DISABLED: "1", ...(filesServer && { TON618_FILES_SERVER_URL: filesServer }) },
  });
  started.push(child);
  const url = `http://127.0.0.1:${port}`;
  for (let i = 0; i < 200; i += 1) {
    if (await fetch(`${url}/icon.svg`).then((r) => r.ok, () => false)) return url;
    await Bun.sleep(100);
  }
  throw new Error("the site did not start");
}
beforeAll(async () => {
  if (!built) return;
  await new Promise((done) => files.listen(0, "127.0.0.1", done));
  [site.on, site.off, site.away] = await Promise.all([start(`http://127.0.0.1:${files.address().port}`), start(), start("http://127.0.0.1:9")]);
}, 60_000);
afterAll(() => {
  for (const child of started) child.kill();
  files.closeAllConnections();
  files.close();
});

/** The path as it is, without what fetch would tidy up. */
const raw = (base, target, headers = "") => new Promise((done, fail) => {
  const { port, host } = new URL(base);
  const socket = createConnection(Number(port), "127.0.0.1", () => socket.write(`GET ${target} HTTP/1.1\r\nHost: ${host}\r\n${headers}Connection: close\r\n\r\n`));
  let text = "";
  socket.setEncoding("latin1").on("data", (d) => { text += d; }).on("end", () => done(text)).on("error", fail);
});
const plain = async (response, status) => {
  expect([response.status, response.headers.get("content-type")]).toEqual([status, "text/plain; charset=utf-8"]);
  expect(await response.text()).toMatch(/^ton618: .+\n$/);
};
/** install.sh of `base` into an empty HOME, as the Add a device dialog's line does it, without pairing. */
async function install(base) {
  const home = mkdtempSync(path.join(tmpdir(), "ton515-home-"));
  try {
    const run = await sh(`curl -fsSL ${base}/install.sh | sh`, { HOME: home, PATH: "/usr/bin:/bin:/usr/sbin:/sbin", TON618_INSTALL_DIR: path.join(home, "bin") });
    const file = path.join(home, "bin/ton618-daemon");
    return { ...run, file: existsSync(file) ? readFileSync(file) : undefined };
  } finally {
    rmSync(home, { recursive: true, force: true });
  }
}
/** Not spawnSync: the stand-in for the server runs in this process. */
const sh = (line, env = process.env) => new Promise((done) => {
  const child = spawn("sh", ["-c", line], { env });
  const run = { stdout: "", stderr: "" };
  for (const name of ["stdout", "stderr"]) child[name].setEncoding("utf8").on("data", (d) => { run[name] += d; });
  child.on("close", (status) => done({ ...run, status }));
});
const TIMEOUT = 60_000;

describe.skipIf(!built)("the built site passes /install.sh and /downloads on (TON-515)", () => {
  test("a daemon comes whole: length, type, HEAD and ranges, never compressed or kept", async () => {
    const url = `${site.on}/downloads/daemon/${asset}`;
    for (const method of ["GET", "HEAD"]) {
      const response = await fetch(url, { method, headers: { "Accept-Encoding": "gzip, br" } });
      expect(response.status).toBe(200);
      expect(Object.fromEntries(["content-length", "content-type", "content-encoding", "cache-control", "accept-ranges", "set-cookie"].map((n) => [n, response.headers.get(n)]))).toEqual({
        "content-length": String(daemon.length), "content-type": "application/octet-stream", "content-encoding": null, "cache-control": "no-store, no-transform", "accept-ranges": "bytes", "set-cookie": null,
      });
      const body = Buffer.from(await response.arrayBuffer());
      expect(method === "HEAD" ? body.length === 0 : body.equals(daemon)).toBe(true);
    }
    const part = await fetch(url, { headers: { Range: "bytes=2-11" } });
    expect([part.status, part.headers.get("content-range"), await part.text()]).toEqual([206, `bytes 2-11/${daemon.length}`, daemon.subarray(2, 12).toString()]);
    const text = await fetch(`${site.on}/downloads/daemon/ton618-daemon-checksums.txt`, { headers: { "Accept-Encoding": "gzip" } });
    expect([text.headers.get("content-length"), text.headers.get("cache-control"), await text.text()]).toEqual([String(sums.length), "no-store, no-transform", sums]);
  }, TIMEOUT);

  test("no path and no header leads anywhere else on the server", async () => {
    asked.length = 0;
    for (const target of [
      "/downloads/daemon/..%2f..%2fapi/health", "/downloads/daemon/%2e%2e%2f..%2f..%2fapi", "/downloads/..%5capi", "/downloads/daemon/.env", "/downloads/@evil.example/x",
      "/downloads/daemon/x%00", "/downloads/daemon/x%0d%0aHost:%20evil", "/api/server-files", "/api/server-files?path=/api/health",
    ]) {
      expect([target, (await raw(site.on, target)).slice(9, 12)]).toEqual([target, "404"]);
    }
    // These are other paths of the site once the dots are gone.
    for (const target of ["/downloads/../api/health", "/downloads/%2e%2e/api/health", "/downloads/%2E%2E/%2e%2e/api/health", "/downloads/.%2e/api", "/downloads//127.0.0.1:1/x", "/%61pi/server-files", "/install.sh/..%2fapi"]) {
      await raw(site.on, target);
    }
    await raw(site.on, "/api/server-files", "x-ton618-server-file: /downloads/daemon/x\r\n");
    await raw(site.on, "/features", "x-ton618-server-file: /downloads/daemon/x\r\n");
    await raw(site.off, "/downloads/daemon/x", "x-ton618-server-file: /downloads/daemon/x\r\n");
    expect(asked).toEqual([]);
    const headers = "X-Forwarded-Host: evil.example\r\nX-Original-URL: /api/health\r\nX-Rewrite-URL: /api/health\r\nx-middleware-rewrite: /api/health\r\nx-invoke-path: /api/health\r\nX-Middleware-Subrequest: proxy:proxy:proxy:proxy:proxy\r\nx-ton618-server-file: /api/health\r\nCookie: ton618_session=s\r\nAuthorization: Bearer t\r\n";
    const reply = await raw(site.on, "/downloads/daemon/ton618-daemon-checksums.txt?path=api/health", headers);
    expect(reply).toContain(sums.trim());
    expect(reply).not.toMatch(/x-middleware|x-nextjs/i);
    expect(new Set(asked.map((a) => a.url))).toEqual(new Set(["/downloads/daemon/ton618-daemon-checksums.txt"]));
    for (const { headers: got } of asked) expect([got.cookie, got.authorization, got["x-forwarded-host"], got["x-original-url"]]).toEqual([undefined, undefined, undefined, undefined]);
  }, TIMEOUT);

  test("a missing file and a server that is away are plain errors, a cut file is no whole one", async () => {
    await plain(await fetch(`${site.on}/downloads/daemon/nope`), 404);
    await plain(await fetch(`${site.away}/downloads/daemon/${asset}`), 503);
    await plain(await fetch(`${site.away}/install.sh`), 503);
    expect((await sh(`curl -fsS -o /dev/null ${site.on}/downloads/daemon/cut`)).status).not.toBe(0);
    expect((await fetch(`${site.on}/install.sh`, { method: "POST" })).status).toBe(405);
  }, TIMEOUT);

  test("without the setting everything is as before", async () => {
    const own = await fetch(`${site.off}/install.sh`);
    expect([own.status, await own.text()]).toEqual([200, script]);
    expect((await fetch(`${site.off}/downloads/daemon/${asset}`)).headers.get("content-type")).toContain("text/html");
    expect((await fetch(`${site.off}/api/server-files`)).status).toBe(404);
    for (const base of [site.on, site.off]) expect((await fetch(`${base}/features`)).headers.get("cache-control")).toBe("no-cache");
  }, TIMEOUT);

  test("install.sh from the site installs the server's daemon, and nothing when the server is away", async () => {
    const run = await install(site.on);
    expect([run.status, run.stderr]).toEqual([0, ""]);
    expect(run.stdout).toContain("Installed ton618-daemon v9.9.9");
    expect(run.file?.equals(daemon)).toBe(true);
    expect((await install(site.away)).file).toBeUndefined();
  }, TIMEOUT);
});
