import assert from "node:assert/strict";
import { afterEach, describe, test } from "node:test";
import { QueryObserver, type QueryClient } from "@tanstack/react-query";
import { createDefaultQueryClient } from "../platform/context";
import { queryKeys } from "./keys";
import { memoryQueryKeys } from "./memory-keys";

// A captain's Drive, memory and home files: every list, search and file is an answer of its own. A refusal
// of one says that none of them may be shown any more, also those that nobody asked for again.

const refusal = (message = "captain not found", status = 404, code = "not_found") => Object.assign(new Error(message), { status, code });
const drive = queryKeys.drive;
let client: QueryClient;
const stops: (() => void)[] = [];
afterEach(() => {
  stops.splice(0).forEach((stop) => stop());
  client.clear();
});

function warm(entries: readonly (readonly unknown[])[]) {
  client = createDefaultQueryClient();
  for (const key of entries) client.setQueryData(key, `SECRET ${key.join("/")}`);
}
const shown = () => JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data ?? null));
const refuse = (key: readonly unknown[], error: unknown = refusal()) =>
  client.fetchQuery({ queryKey: key, queryFn: () => Promise.reject(error), staleTime: 0, retry: false }).catch(() => undefined);
/** Something on screen reads `key`. */
function watch(key: readonly unknown[], queryFn: () => Promise<unknown>) {
  const observer = new QueryObserver(client, { queryKey: key, queryFn, staleTime: Infinity, retry: false });
  stops.push(observer.subscribe(() => undefined));
  return observer;
}

const DRIVE = [drive.summary("cap"), drive.entries("cap", {}), drive.entries("cap", { q: "plan" }), drive.stat("cap", "a.md"), drive.text("cap", "a.md"), drive.versions("cap", "a.md")];

describe("a refused read of a captain", () => {
  for (const refusedKey of [drive.entries("cap", { q: "new" }), drive.stat("cap", "a.md"), drive.text("cap", "a.md"), drive.summary("cap")]) {
    test(`${refusedKey[2]}: nothing of the Drive stays in memory`, async () => {
      warm(DRIVE);
      await refuse(refusedKey);
      assert.doesNotMatch(shown(), /SECRET/);
    });
  }

  test("403 counts too, and other captains keep theirs", async () => {
    warm([...DRIVE, drive.entries("other", {})]);
    await refuse(drive.entries("cap", { q: "new" }), refusal("Access changed", 403, "forbidden"));
    assert.equal(shown(), JSON.stringify(["SECRET drive/other/entries/[object Object]"]));
  });

  test("what is on screen shows the refusal at once, without asking again, and comes back with access", async () => {
    warm(DRIVE);
    let asked = 0;
    const open = watch(drive.text("cap", "a.md"), async () => `answer ${++asked}`);
    assert.match(String(open.getCurrentResult().data), /SECRET/);
    await refuse(drive.entries("cap", { q: "new" }));
    const { data, status, fetchStatus } = open.getCurrentResult();
    assert.deepEqual([data, status, fetchStatus], [undefined, "error", "idle"]);
    assert.equal(asked, 0);
    await client.invalidateQueries({ queryKey: drive.captain("cap") });
    assert.equal(open.getCurrentResult().data, "answer 1");
  });

  test("an answer that was on its way when access ended never arrives", async () => {
    warm([]);
    let answer: (text: string) => void = () => undefined;
    const slow = watch(drive.text("cap", "a.md"), () => new Promise((resolve) => (answer = resolve)));
    await refuse(drive.entries("cap", {}));
    answer("SECRET late");
    await new Promise((resolve) => setTimeout(resolve, 5));
    assert.deepEqual([slow.getCurrentResult().data, slow.getCurrentResult().status], [undefined, "error"]);
    assert.doesNotMatch(shown(), /SECRET/);
  });

  test("a file that is gone, a lost connection and a full server say nothing about access", async () => {
    for (const error of [refusal("drive entry not found"), refusal("database away", 503, "database_away"), new Error("Failed to fetch")]) {
      warm(DRIVE);
      await refuse(drive.stat("cap", "gone.md"), error);
      assert.equal(shown().split("SECRET").length - 1, DRIVE.length);
    }
  });

  test("memory and home files follow the same rule, each for itself", async () => {
    const memory = [memoryQueryKeys.list("cap"), memoryQueryKeys.list("cap", { q: "plan" })];
    const home = [queryKeys.bots.files("cap"), queryKeys.bots.file("cap", "SOUL.md"), queryKeys.bots.soul("cap")];
    warm([...memory, ...home, queryKeys.bots.card("cap"), drive.summary("cap")]);
    await refuse(memoryQueryKeys.list("cap", { q: "new" }));
    assert.doesNotMatch(shown(), /SECRET memory/);
    assert.match(shown(), /SECRET bots\/cap\/file/);
    await refuse(queryKeys.bots.file("cap", "none.md"), refusal("file not found"));
    assert.match(shown(), /SECRET bots\/cap\/files/);
    await refuse(queryKeys.bots.files("cap"), refusal("thread not found"));
    assert.doesNotMatch(shown(), /SECRET bots\/cap\/(file|soul)/);
    assert.match(shown(), /SECRET bots\/cap\/card/);
    assert.match(shown(), /SECRET drive\/cap\/summary/);
  });
});
