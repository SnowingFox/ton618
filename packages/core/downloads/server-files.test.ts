import assert from "node:assert/strict";
import { createServer, type IncomingHttpHeaders, type IncomingMessage, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import { after, before, beforeEach, describe, it as test } from "node:test";
import { isServerFile, serveServerFile, serverFilePath } from "./server-files";

const FILE = Buffer.alloc(3_000_000, "ton618 daemon ");
const PAGE = { "content-type": "text/html; charset=utf-8" };
const asked: { path?: string; method?: string; headers: IncomingHttpHeaders }[] = [];
let answer: (request: IncomingMessage, response: ServerResponse) => void;
const reply = (status: number, headers: Record<string, string>, body: string | Buffer = "") => {
  answer = (_request, response) => void response.writeHead(status, headers).end(body);
};
const server = createServer((request, response) => {
  asked.push({ path: request.url, method: request.method, headers: request.headers });
  answer(request, response);
});
let origin = "";
const realError = console.error;
before(async () => {
  console.error = () => undefined;
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
  origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
after(() => {
  console.error = realError;
  server.closeAllConnections();
  server.close();
});
beforeEach(() => {
  asked.length = 0;
  reply(200, { "content-type": "application/octet-stream", "content-length": String(FILE.length) }, FILE);
});

const get = (path: string, init: RequestInit = {}, at = origin) => serveServerFile(new Request(`https://site.example${path}`, init), path, at);
const plainError = async (response: Response, status: number) => {
  assert.equal(response.status, status);
  assert.equal(response.headers.get("content-type"), "text/plain; charset=utf-8");
  assert.match(response.headers.get("cache-control") ?? "", /no-store/);
  assert.match(await response.text(), /^ton618: .+\n$/);
};
const field = (response: Response, ...names: string[]) => names.map((name) => response.headers.get(name));

describe("files of ton618-server on the site (TON-515)", () => {
  test("which paths they are, and what the server is asked for", () => {
    for (const path of [
      "/install.sh", "/downloads/daemon/ton618-daemon-linux-arm64", "/downloads/daemon/ton618-daemon-checksums.txt.minisig",
      "/downloads/desktop/latest-mac.yml", "/downloads/desktop/ton618-desktop-0.2.6-mac-arm64.dmg", "/downloads/desktop/ton618-desktop-0.2.6-linux-x86_64.AppImage",
    ]) {
      assert.deepEqual([isServerFile(path), serverFilePath(path)], [true, path]);
    }
    for (const path of ["/downloads", "/downloads/", "/downloads/desktop", "/downloads/desktop/"]) {
      assert.deepEqual([isServerFile(path), serverFilePath(path)], [true, "/downloads/desktop/"]);
    }
    for (const path of [
      "/downloads/../api/auth/me", "/downloads/%2e%2e/api/auth/me", "/downloads/..%2fapi", "/downloads/daemon/.env", "/downloads/.git/config",
      "/downloads//api", "/downloads/a b", "/downloads/a\\b", "/downloads/a?b", "/downloads/a#b", "/downloads/daemon/x@evil.example", "/downloads/%00",
    ]) {
      assert.equal(serverFilePath(path), undefined, path);
    }
    for (const path of ["/", "/install.sh.txt", "/install", "/downloadsx", "/api/downloads/x", "/features"]) assert.equal(isServerFile(path), false, path);
  });

  test("the file comes whole, with its length and type, and is never kept or changed", async () => {
    const response = await get("/downloads/daemon/ton618-daemon-linux-arm64");
    assert.equal(response.status, 200);
    assert.deepEqual(field(response, "content-length", "content-type", "cache-control"), [String(FILE.length), "application/octet-stream", "no-store, no-transform"]);
    assert.ok(FILE.equals(Buffer.from(await response.arrayBuffer())));
  });

  test("the server learns the path and the range, and nothing about the caller", async () => {
    const told = {
      cookie: "ton618_session=s", authorization: "Bearer t", "x-forwarded-for": "1.2.3.4", "cf-connecting-ip": "1.2.3.4",
      "x-forwarded-host": "evil.example", "x-original-url": "/api/auth/me", "x-http-method-override": "DELETE",
    };
    await get("/downloads/daemon/x", { headers: { ...told, range: "bytes=0-9", "if-range": '"a"' } });
    const { path, headers } = asked[0]!;
    assert.equal(path, "/downloads/daemon/x");
    assert.deepEqual([headers.range, headers["if-range"], headers["accept-encoding"], `http://${headers.host}`], ["bytes=0-9", '"a"', "identity", origin]);
    for (const name of Object.keys(told)) assert.equal(headers[name], undefined, name);
  });

  test("HEAD, a part, an unchanged file and a wrong range keep their meaning", async () => {
    reply(200, { "content-length": "77", "accept-ranges": "bytes" });
    const head = await get("/downloads/daemon/x", { method: "HEAD" });
    assert.deepEqual([head.status, ...field(head, "content-length", "accept-ranges"), head.body, asked[0]?.method], [200, "77", "bytes", null, "HEAD"]);
    reply(206, { "content-range": "bytes 2-4/9", "content-length": "3" }, "cde");
    const part = await get("/downloads/daemon/x", { headers: { range: "bytes=2-4" } });
    assert.deepEqual([part.status, ...field(part, "content-range"), await part.text()], [206, "bytes 2-4/9", "cde"]);
    reply(304, { "last-modified": "Sat, 26 Dec 2026 00:00:00 GMT" });
    assert.equal((await get("/downloads/daemon/x")).status, 304);
    reply(416, { "content-range": "bytes */9" });
    assert.equal((await get("/downloads/daemon/x")).status, 416);
  });

  test("the install script comes whole or not at all, with a length, also for HEAD", async () => {
    const script = "#!/bin/sh\necho ton618 – ok\n";
    const length = String(Buffer.byteLength(script));
    const type = { "content-type": "text/x-shellscript; charset=utf-8" };
    answer = (request, response) => void response.writeHead(request.method === "GET" ? 200 : 405, type).end(script);
    const got = await get("/install.sh", { headers: { range: "bytes=0-3" } });
    assert.deepEqual([got.status, ...field(got, "content-type", "content-length"), await got.text()], [200, type["content-type"], length, script]);
    assert.equal(asked[0]?.headers.range, undefined);
    const head = await get("/install.sh", { method: "HEAD" });
    assert.deepEqual([head.status, ...field(head, "content-length"), head.body], [200, length, null]);
    answer = (_request, response) => {
      response.writeHead(200, type).write("#!/bin/sh\nrm");
      setTimeout(() => response.destroy(), 20);
    };
    await plainError(await get("/install.sh"), 503);
  });

  test("a missing file, a page, a redirect and a broken server are plain errors", async () => {
    reply(404, {}, "404 page not found\n");
    await plainError(await get("/downloads/daemon/nope"), 404);
    for (const [status, headers] of [[200, PAGE], [500, PAGE], [401, {}], [302, { location: "https://evil.example/x" }], [502, {}]] as const) {
      reply(status, headers, "<!doctype html>");
      for (const path of ["/install.sh", "/downloads/daemon/x"]) await plainError(await get(path), 503);
    }
  });

  test("a server that is away, a wrong setting, and a path that is no file", async () => {
    await plainError(await get("/install.sh", {}, "http://127.0.0.1:9"), 503);
    await plainError(await get("/install.sh", {}, "file:///etc"), 503);
    await plainError(await get("/install.sh", {}, " "), 404);
    await plainError(await get("/downloads/%2e%2e/api"), 404);
    assert.equal(asked.length, 0);
    await get("/downloads/daemon/x", {}, `${origin}/api/`);
    assert.equal(asked[0]?.path, "/downloads/daemon/x");
  });

  test("the desktop page is a page, or leads to GitHub and nowhere else", async () => {
    reply(200, PAGE, "<!doctype html>");
    assert.equal((await get("/downloads/desktop")).status, 200);
    assert.equal(asked[0]?.path, "/downloads/desktop/");
    const github = "https://github.com/SnowingFox/ton618/releases/latest";
    reply(302, { location: github });
    const away = await get("/downloads");
    assert.deepEqual([away.status, ...field(away, "location")], [302, github]);
    for (const location of ["/downloads/desktop/", "https://github.com.evil.example/", "http://github.com/"]) {
      reply(302, { location });
      await plainError(await get("/downloads/desktop"), 503);
    }
  });
});
