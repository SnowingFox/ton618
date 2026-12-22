// Prints, as shell statements, what this person's shell files export (TON-370). It runs on their
// computer for start-codex; the values never leave it, and are in no file and on no command line.
//
// The files run the way Codex runs them itself (a login shell, then .zshrc or .bashrc), without
// this turn's variables, with no input, no terminal and no output, for at most five seconds.
import { spawn } from "node:child_process";
import { writeSync } from "node:fs";
import { userInfo } from "node:os";
import { basename, dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const LIMIT_MS = 5000; // harness.shellFilesLimit
const MAX_TEXT = 100_000; // one variable holds it all, and Linux allows 128 KiB for one
const RC = { zsh: '"${ZDOTDIR:-$HOME}/.zshrc"', bash: '"$HOME/.bashrc"' };
// The shell's own, and what Codex sets for each command so that its output stays plain.
const SKIP = new Set(
  "_ PWD OLDPWD SHLVL HOME PATH ZDOTDIR BASH_ENV ENV SHELLOPTS BASHOPTS UID EUID GID EGID PPID USERNAME IFS LINES COLUMNS TERM NO_COLOR COLORTERM PAGER GIT_PAGER GH_PAGER DISABLE_AUTO_UPDATE ZSH_TMUX_AUTOSTART".split(" "),
);
const self = fileURLToPath(import.meta.url);
const quote = (s) => `'${s.replaceAll("'", `'\\''`)}'`;

if (process.argv[2] === "print") {
  const env = { ...process.env, NODE_OPTIONS: process.env.TON618_NODE_OPTIONS };
  writeSync(3, `${JSON.stringify(env)}\n`);
  process.exit(0);
}

const bin = join(dirname(self), "bin");
const own = new Set((process.env.TON618_OWN_VARS ?? "").split(" "));
const withoutBin = (path) => (path ?? "").split(":").filter((p) => p.startsWith("/") && p !== bin).join(":");

function statements(shellEnv) {
  const lines = [];
  let size = 0;
  for (const [name, value] of Object.entries(shellEnv).sort(([a], [b]) => (a < b ? -1 : 1))) {
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name) || SKIP.has(name) || own.has(name) || /^(TON618|CODEX)_/.test(name)) continue;
    if (value === process.env[name] || value.includes("\uFFFD")) continue;
    const line = `export ${name}=${quote(value)}`;
    if (size + Buffer.byteLength(line) > MAX_TEXT) continue;
    size += Buffer.byteLength(line) + 1;
    lines.push(line);
  }
  const path = quote(withoutBin(shellEnv.PATH));
  lines.push(process.env.TON618_KEEP_PATH ? `export PATH="$PATH":${path}` : `export PATH=${path}:"$PATH"`);
  return lines.join("\n");
}

const env = { DISABLE_AUTO_UPDATE: "true", ZSH_TMUX_AUTOSTART: "false" };
for (const [name, value] of Object.entries(process.env)) {
  if (name === "HOME" || (!own.has(name) && !name.startsWith("TON618_"))) env[name] = value;
}
env.PATH = withoutBin(process.env.PATH);

let shell = process.env.SHELL || userInfo().shell || "";
if (!RC[basename(shell)]) shell = process.platform === "darwin" ? "/bin/zsh" : "/bin/bash";
// One line, so that no alias from the person's files applies to it.
const script = `_ton618_rc=${RC[basename(shell)]}; [ -f "$_ton618_rc" ] && . "$_ton618_rc"; TON618_NODE_OPTIONS="\${NODE_OPTIONS-}" NODE_OPTIONS= ${quote(process.execPath)} ${quote(self)} print`;
// detached: its own session, so it has no terminal to ask on and can be ended as a whole.
const child = spawn(shell, ["-lc", script], { env, cwd: process.env.HOME, detached: true, stdio: ["ignore", "ignore", "ignore", "pipe"] });

function end(text, stop) {
  if (stop && child.pid) {
    try {
      process.kill(-child.pid, "SIGKILL");
    } catch {}
  }
  if (text) writeSync(1, text);
  process.exit(0);
}
let out = "";
child.stdio[3].setEncoding("utf8").on("data", (chunk) => {
  out += chunk;
  if (!out.endsWith("\n")) return;
  // Something the files started in the background may still run (an ssh-agent): leave it.
  let text = "";
  try {
    text = statements(JSON.parse(out));
  } catch {}
  end(text, false);
});
child.on("error", () => end("", false));
child.on("exit", () => setTimeout(() => end("", true), 200));
for (const signal of ["SIGTERM", "SIGINT", "SIGHUP"]) process.on(signal, () => end("", true));
setTimeout(() => end("", true), LIMIT_MS);
