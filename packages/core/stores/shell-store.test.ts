import assert from "node:assert/strict";
import { beforeEach, describe, it as test } from "node:test";
import {
  BOT_WORKSPACE_PANEL_MAX_ENTRIES,
  resolveBotWorkspacePanelOpen,
  sanitizeBotWorkspacePanelOpen,
  useShellStore,
  type ShellState,
  type ShellStore,
} from "./shell-store";

function mergePersisted(persisted: unknown): ShellStore {
  const merge = useShellStore.persist.getOptions().merge;
  if (!merge) throw new Error("shell store has no merge");
  return merge(persisted, useShellStore.getState()) as ShellStore;
}

function partialize(state: ShellStore): Partial<ShellState> {
  const fn = useShellStore.persist.getOptions().partialize;
  if (!fn) throw new Error("shell store has no partialize");
  return fn(state) as Partial<ShellState>;
}

describe("shell-store per-bot workspace panel", () => {
  beforeEach(() => {
    useShellStore.getState().reset();
  });

  test("a bot's panel defaults to open", () => {
    const state = useShellStore.getState();
    assert.deepEqual(state.workspacePanelOpenByBot, {});
    assert.equal(resolveBotWorkspacePanelOpen(state.workspacePanelOpenByBot, "bot-1"), true);
    assert.equal(resolveBotWorkspacePanelOpen(undefined, "bot-1"), true);
    assert.equal(resolveBotWorkspacePanelOpen({ "bot-1": false }, undefined), true);
  });

  test("a bot without its own entry follows the bot-wide preference", () => {
    // The pre-existing bot-kind flag (closed before per-bot memory existed) is respected.
    assert.equal(resolveBotWorkspacePanelOpen({}, "bot-1", false), false);
    assert.equal(resolveBotWorkspacePanelOpen(undefined, "bot-1", false), false);
    assert.equal(resolveBotWorkspacePanelOpen({ "bot-1": true }, "bot-1", false), true);
    assert.equal(resolveBotWorkspacePanelOpen({ "bot-1": false }, "bot-1", true), false);

    // Toggling an untouched bot flips from the fallback, not from "open".
    useShellStore.getState().setWorkspacePanelOpen("bot", false);
    useShellStore.getState().toggleBotWorkspacePanel("bot-1");
    assert.deepEqual(useShellStore.getState().workspacePanelOpenByBot, { "bot-1": true });

    // A persisted bot-kind preference survives merge and drives untouched bots.
    const merged = mergePersisted({ workspacePanelOpenByKind: { bot: false, thread: true } });
    assert.equal(merged.workspacePanelOpenByKind.bot, false);
    assert.equal(
      resolveBotWorkspacePanelOpen(
        merged.workspacePanelOpenByBot,
        "bot-2",
        merged.workspacePanelOpenByKind.bot,
      ),
      false,
    );
  });

  test("toggle flips one bot without touching others", () => {
    const { toggleBotWorkspacePanel, setBotWorkspacePanelOpen } = useShellStore.getState();
    toggleBotWorkspacePanel("bot-1");
    let map = useShellStore.getState().workspacePanelOpenByBot;
    assert.deepEqual(map, { "bot-1": false });
    assert.equal(resolveBotWorkspacePanelOpen(map, "bot-2"), true);

    toggleBotWorkspacePanel("bot-1");
    setBotWorkspacePanelOpen("bot-2", false);
    map = useShellStore.getState().workspacePanelOpenByBot;
    assert.deepEqual(map, { "bot-1": true, "bot-2": false });

    // Ignores empty ids.
    toggleBotWorkspacePanel("");
    assert.equal(useShellStore.getState().workspacePanelOpenByBot, map);

    // Thread kind state is independent.
    assert.equal(useShellStore.getState().workspacePanelOpenByKind.thread, false);
  });

  test("per-bot state is persisted and reset clears it", () => {
    useShellStore.getState().setBotWorkspacePanelOpen("bot-9", false);
    assert.deepEqual(partialize(useShellStore.getState()).workspacePanelOpenByBot, {
      "bot-9": false,
    });
    useShellStore.getState().reset();
    assert.deepEqual(useShellStore.getState().workspacePanelOpenByBot, {});
  });

  test("merge keeps only boolean entries and ignores non-objects", () => {
    const merged = mergePersisted({
      workspacePanelOpenByBot: {
        a: false,
        b: "yes",
        c: 1,
        d: null,
        e: true,
        "": false,
      },
    });
    assert.deepEqual(merged.workspacePanelOpenByBot, { a: false, e: true });

    assert.deepEqual(
      mergePersisted({ workspacePanelOpenByBot: "nope" }).workspacePanelOpenByBot,
      {},
    );
    assert.deepEqual(
      mergePersisted({ workspacePanelOpenByBot: [true] }).workspacePanelOpenByBot,
      {},
    );
    assert.deepEqual(mergePersisted(undefined).workspacePanelOpenByBot, {});
  });

  test("caps to the newest 200 bots", () => {
    const raw: Record<string, boolean> = {};
    for (let i = 0; i < BOT_WORKSPACE_PANEL_MAX_ENTRIES + 5; i += 1) {
      raw[`bot-${i}`] = i % 2 === 0;
    }
    const sanitized = sanitizeBotWorkspacePanelOpen(raw);
    const keys = Object.keys(sanitized);
    assert.equal(keys.length, BOT_WORKSPACE_PANEL_MAX_ENTRIES);
    assert.equal(keys[0], "bot-5");
    assert.equal(keys[keys.length - 1], `bot-${BOT_WORKSPACE_PANEL_MAX_ENTRIES + 4}`);

    // Writing re-inserts the key as newest, so the oldest is dropped instead.
    useShellStore.setState({ workspacePanelOpenByBot: sanitized });
    useShellStore.getState().setBotWorkspacePanelOpen("bot-5", true);
    useShellStore.getState().setBotWorkspacePanelOpen("new-bot", false);
    const after = Object.keys(useShellStore.getState().workspacePanelOpenByBot);
    assert.equal(after.length, BOT_WORKSPACE_PANEL_MAX_ENTRIES);
    assert.ok(!after.includes("bot-6"));
    assert.ok(after.includes("bot-5"));
    assert.equal(after[after.length - 1], "new-bot");
    assert.equal(after[after.length - 2], "bot-5");
  });
});
