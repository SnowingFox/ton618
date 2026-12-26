#!/usr/bin/env bun
import { spawn } from "node:child_process";
import { commandFor, countTests, missingFor, testFiles } from "./test-groups.mjs";

// bun scripts/run-test-group.mjs <group> [--jobs n] [part of a file name ...]
//
// CI runs scripts, desktop, site and worker (.github/workflows/script-tests.yml). `browser` drives a real Chromium and
// took about six minutes on a Mac: run it before a release, and the files of what you changed before a pull request.
// Every file gets a process of its own, a few at a time. The output of a file is shown when it fails.

const args = process.argv.slice(2);
const at = args.indexOf("--jobs");
const jobs = at < 0 ? 3 : Number(args.splice(at, 2)[1]);
const [group, ...names] = args;
const all = testFiles();
const files = all.filter((t) => t.group === group && (names.length === 0 || names.some((name) => t.file.includes(name)))).map((t) => t.file);
if (files.length === 0 || !(jobs >= 1)) {
  console.error(`usage: run-test-group.mjs <${[...new Set(all.map((t) => t.group))].join(" | ")}> [--jobs n] [part of a file name ...]\nno test file matches`);
  process.exit(2);
}
const missing = await missingFor(group);
if (missing) {
  console.error(`${group}: this needs ${missing}`);
  process.exit(2);
}

const failed = [];
const waiting = [...files];
async function work() {
  for (let file = waiting.shift(); file; file = waiting.shift()) {
    const began = Date.now();
    const { cwd, command } = commandFor(group, [file]);
    const child = spawn(command[0], command.slice(1), { cwd, stdio: ["ignore", "pipe", "pipe"] });
    let output = "";
    child.stdout.on("data", (chunk) => (output += chunk));
    child.stderr.on("data", (chunk) => (output += chunk));
    const code = await new Promise((resolve) => child.on("close", resolve).on("error", (error) => ((output += error), resolve(1))));
    const { passed, skipped } = countTests(output);
    const good = code === 0 && passed > 0; // a file whose tests are all skipped has tested nothing
    if (!good) {
      failed.push(file);
      console.log(output);
    }
    console.log(`${good ? "pass" : "FAIL"} ${file}: ${passed} passed${skipped ? `, ${skipped} skipped` : ""} (${((Date.now() - began) / 1000).toFixed(1)} s)`);
  }
}
await Promise.all(Array.from({ length: jobs }, work));
console.log(failed.length ? `\n${failed.length} of ${files.length} files failed:\n  ${failed.join("\n  ")}` : `\nall ${files.length} files passed`);
process.exit(failed.length ? 1 : 0);
