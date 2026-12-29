import { describe, expect, test } from "bun:test";
import * as React from "react";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, queryKeys, useCore, type AuthMe, type ChatBlock, type MessageSource, type PlatformAdapter, type SteerBlock, type ToolCallBlock, type TurnRecord } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { TurnView } from "./turn-view";

// TON-357: in a turn where nobody wrote, the chat shows what the captain wrote for the owner. The server marks
// each crew message as done or routine; a captain can mark its turn. Without a mark everything is as before.

const PLATFORM: PlatformAdapter = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:18618", wsBaseUrl: "ws://127.0.0.1:18618", openExternal: () => undefined };
const VIEWER: AuthMe = { kind: "user", workspaceId: "ws-1", activeWorkspaceId: "ws-1", userId: "u-owner", name: "Owner", role: "owner", signedIn: true };
const ROOM: ChatRoom = { members: [{ userId: "u-owner", name: "Owner", owner: true }], viewerId: "u-owner", captain: { id: "cap-1", name: "aaa" } };

function Seed(): null {
  useCore().queryClient.setQueryData(queryKeys.auth.me(), VIEWER);
  return null;
}
type Turn = { turn: TurnRecord; blocks: ChatBlock[]; live?: boolean };
function chat(...turns: Turn[]): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed />
            <ChatRoomContext.Provider value={ROOM}>
              {turns.map((t, i) => <TurnView key={t.turn.id} threadId="cap-1" turn={t.turn} blocks={t.blocks} isActiveTurn={t.live} isLatestTurn={i === turns.length - 1} prevTurnId={turns[i - 1]?.turn.id} nextTurnId={turns[i + 1]?.turn.id} />)}
            </ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const at = "2026-12-22T01:00:05Z";
let seq = 0;
const base = () => ({ id: `b${++seq}`, turnId: "t", seq, createdAt: at });
const text = (content: string, streaming = false): ChatBlock => ({ ...base(), kind: "text", content, streaming });
const tool = (over: Partial<ToolCallBlock> = {}): ToolCallBlock => ({ ...base(), kind: "tool_call", callId: `c${seq}`, toolName: "Bash", category: "shell", status: "completed", input: { command: "ls" }, startedAt: at, ...over });
const forOwner = (via = "mark") => tool({ toolName: "ton618_for_owner", toolKind: "for_owner", display: "hidden", category: "other", input: { via } });
const steer = (source: MessageSource | undefined, over: Partial<SteerBlock> = {}): SteerBlock => ({ ...base(), kind: "steer", steerId: `s${seq}`, text: source ? "[crew update]" : "and now?", source, fromPerson: !source, ...over });
const wrote = (report?: MessageSource["report"]): MessageSource => ({ kind: "thread", threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations", report });
const update = (report: MessageSource["report"], ...status: string[]): MessageSource => ({ kind: "crew_update", report, items: status.map((s, i) => ({ threadId: `crew-${i}`, threadCode: `TH-${i + 1}`, title: `Work ${i}`, status: s, summary: "The other shots are in Drive." })) });
/** A reminder the captain set for itself, and one that anybody else set. */
const timer: MessageSource = { kind: "timer", wakeupId: "w1", setAt: at, report: "routine" };
const theirs: MessageSource = { kind: "timer", wakeupId: "w2", setAt: at };
const flow: MessageSource = { kind: "flow", title: "FL-33" };
let n = 0;
const opened = (source: MessageSource | undefined, blocks: ChatBlock[], live = false): Turn => ({
  blocks, live,
  turn: { id: `turn-${++n}`, threadId: "cap-1", turnIndex: n, source, senderUserId: source ? undefined : "u-owner", userMessage: source ? "[wake-up] Look again" : "How is it going?",
    harness: "claude-code", modelKey: "claude-opus-5-5", routeId: "official", status: live ? "running" : "completed", startedAt: "2026-12-22T01:00:00Z", completedAt: live ? undefined : "2026-12-22T01:00:20Z" } as TurnRecord,
});

const ANSWER = 'data-slot="chat-answer"';
const LIVE = 'data-slot="chat-working-summary"';
const EARLIER = 'data-slot="earlier-updates"';
const ROW = 'data-slot="inbound-message"';
const count = (html: string, needle: string) => html.split(needle).length - 1;
const nothing = (html: string) => {
  expect(html).toContain('data-quiet="true"');
  for (const drawn of [ROW, ANSWER, EARLIER, LIVE, 'data-slot="chat-captain"']) expect(html).not.toContain(drawn);
};
/** The captain's messages on screen are exactly these, with no crew row. */
const shows = (html: string, ...texts: string[]) => {
  expect(count(html, ANSWER)).toBe(texts.length);
  for (const t of texts) expect(html).toContain(t);
  expect(html).not.toContain(ROW);
};

describe("a routine crew message", () => {
  test("shows nothing, whatever the captain wrote", () => {
    for (const source of [wrote("routine"), update("routine", "completed"), update("routine", "completed", "failed")]) {
      for (const blocks of [[text("Told TH-7 to restack.")], [text("Note."), tool(), text("Told TH-7 to restack.")], [tool(), text("[no-reply]")], []]) nothing(chat(opened(source, blocks)));
    }
  });

  test("messages that came in later don't change that, reminders and stopped crew neither", () => {
    nothing(chat(opened(wrote("routine"), [text("Told TH-7."), steer(update("routine", "completed")), tool(), text("Told TH-8.")])));
  });

  test("several that waited together count by their common mark", () => {
    const folded = { mergedSteerIds: ["a", "b"], text: "[crew update]\n\n[crew update]" };
    nothing(chat(opened(wrote("routine"), [text("Told TH-7."), steer(update("routine", "completed"), folded), text("Told TH-8.")])));
    shows(chat(opened(wrote("routine"), [text("Told TH-7."), steer(update("done", "completed"), folded), text("All are merged.")])), "All are merged.");
  });

  test("an image or a file in the captain's text still shows", () => {
    expect(chat(opened(wrote("routine"), [text("Here: ![shot](/api/drive/cap-1/files/a.png)"), tool(), text("[no-reply]")]))).toContain("a.png");
  });

  test("subagents the captain used don't show", () => {
    const task = { ...base(), kind: "task", task: { taskId: "k1", kind: "subagent", title: "Check it", status: "completed", startedAt: at, completedAt: at } } as ChatBlock;
    nothing(chat(opened(wrote("routine"), [task, text("[no-reply]")])));
    nothing(chat(opened(wrote("routine"), [task], true)));
  });
});

describe("a finished job", () => {
  test("shows one message: the captain's last word, without its notes", () => {
    for (const source of [wrote("done"), update("done", "completed"), update("done", "cancelled")]) {
      const html = chat(opened(source, [text("Looking at the PR first."), tool(), text(`Long note. ${"word ".repeat(70)}`), tool(), text("PR 321 is merged.")]));
      shows(html, "PR 321 is merged.");
      expect(html).not.toContain("Looking at the PR first.");
      expect(html).not.toContain("Long note.");
    }
  });

  test("the captain can still say nothing", () => {
    nothing(chat(opened(wrote("done"), [tool(), text("[no-reply]")])));
  });

  test("a failed crew shows only the captain's message", () => {
    shows(chat(opened(update("done", "failed"), [tool(), text("TH-1 is out of credits.")])), "TH-1 is out of credits.");
  });

  test("its message is never lost when other crew write in between", () => {
    // The captain was still at work on it when a routine message came in.
    shows(chat(opened(wrote("routine"), [text("[no-reply]"), steer(wrote("done")), tool(), steer(wrote("routine")), text("The job is done.")])), "The job is done.");
    shows(chat(opened(wrote("done"), [text("Checking it."), steer(wrote("routine")), tool(), text("The job is done.")])), "Checking it.", "The job is done.");
    shows(chat(opened(wrote("done"), [steer(wrote("routine")), text("The job is done.")])), "The job is done.");
  });

  test("only [no-reply] settles it: a routine answer after that stays away", () => {
    nothing(chat(opened(wrote("done"), [tool(), text("[no-reply]"), steer(wrote("routine")), text("Told TH-7.")])).replace(EARLIER, ""));
    shows(chat(opened(wrote("routine"), [text("Told TH-7."), steer(update("done", "completed")), text("All five are merged.")])), "All five are merged.");
  });
});

describe("a turn the captain marked for its owner", () => {
  test("shows its last message, whoever opened it", () => {
    for (const source of [wrote("routine"), update("routine", "completed"), timer]) {
      shows(chat(opened(source, [text("Hm."), forOwner(), text("I told you something wrong: it is 7, not 9.")])), "I told you something wrong: it is 7, not 9.");
      shows(chat(opened(source, [tool(), forOwner(), tool(), steer(wrote("routine")), text("It is 7, not 9.")])), "It is 7, not 9.");
    }
  });

  test("never loses it when the captain wrote it before the mark or went on after it", () => {
    for (const blocks of [
      [text("It is 7, not 9."), forOwner(), text("[no-reply]")],
      [forOwner(), text("It is 7, not 9."), tool(), text("[no-reply]")],
      [text("It is 7, not 9."), forOwner()],
      [forOwner(), text("It is 7, not 9."), tool(), steer(wrote("routine")), text("[no-reply]")],
    ]) {
      shows(chat(opened(wrote("routine"), blocks)), "It is 7, not 9.");
    }
  });

  test("a question on an issue counts too", () => {
    shows(chat(opened(wrote("routine"), [forOwner("ask"), text("I asked you on TON-9.")])), "I asked you on TON-9.");
    nothing(chat(opened(wrote("routine"), [text("Note."), forOwner("ask"), text("[no-reply]")])));
  });
});

describe("a reminder", () => {
  test("that the captain set for itself is routine", () => {
    nothing(chat(opened(timer, [tool(), text("Still building.")])));
    nothing(chat(opened(timer, [text("Checking."), steer(wrote("routine")), text("Told TH-7.")])));
    shows(chat(opened(undefined, [text("On it."), steer(timer), text("Deployed.")])), "On it.", "Deployed.");
    expect(chat(opened(timer, [text("Still building.")]), opened(undefined, [text("Yes.")])).replace(/<[^>]+>/g, "")).toContain("1 earlier update");
  });

  test("that anybody else set, or nobody knows who, shows like a person's message", () => {
    for (const blocks of [[tool(), text("It is 9:00.")], [tool(), text("[no-reply]")]]) {
      const html = chat(opened(theirs, blocks));
      expect(html).toContain(ROW);
      expect(html.includes("It is 9:00.")).toBe(blocks.length === 2 && html.includes(ANSWER));
    }
    expect(chat(opened(theirs, [tool()], true))).toContain(LIVE);
  });
});

test("a nudge about idle flows has no row; what the captain has to say shows as one message", () => {
  nothing(chat(opened(flow, [text("Looking."), tool(), text("[no-reply]")])));
  shows(chat(opened(flow, [text("Looking."), tool(), text("FL-1 waits for you.")])), "FL-1 waits for you.");
});

describe("the last message on screen, case by case", () => {
  type Case = { name: string; source: MessageSource | null; status?: TurnRecord["status"]; last: string; blocks: Array<["text" | "mark", string] | ["tool", string?] | ["thinking"] | ["steer", MessageSource | null]> };
  const cases = JSON.parse(readFileSync(join(import.meta.dir, "fixtures/captain-chat-cases.json"), "utf8")) as Case[];
  test.each(cases.map((c) => [c.name, c] as const))("%s", (_, c) => {
    const blocks = c.blocks.map((b): ChatBlock => {
      if (b[0] === "text") return text(b[1]);
      if (b[0] === "mark") return forOwner(b[1]);
      if (b[0] === "steer") return steer(b[1] ?? undefined);
      return b[0] === "tool" ? tool(b[1] ? { toolName: b[1], category: "other" } : {}) : ({ ...base(), kind: "thinking", content: "hm" } as ChatBlock);
    });
    const t = opened(c.source ?? undefined, blocks, c.status === "running");
    if (c.status) t.turn.status = c.status;
    const answers = chat(t).split(ANSWER).slice(1);
    if (c.last) expect(answers.at(-1)).toContain(c.last.split(/: !\[| word/)[0]!);
    else expect(answers).toEqual([]);
  });
});

describe("malformed leading marker on automation notes (TON-612)", () => {
  const automation: MessageSource = { kind: "automation", automationId: "a-1", automationName: "FL-40" };
  const flow: MessageSource = { kind: "flow", title: "FL-40" };
  const timer: MessageSource = { kind: "timer", wakeupId: "w-1" };
  const outcome: MessageSource = { kind: "outcome", metric: "Tests" };
  const glued = "[no-reply]已将 FL-40 的 official 步骤更新为 todo 并设置提醒。";

  test("hides a glued leading [no-reply] on automation, flow, timer and outcome replies", () => {
    for (const source of [automation, flow, timer, outcome]) {
      const html = chat(opened(source, [text(glued)]));
      expect(html).not.toContain("[no-reply]");
      expect(html).not.toContain("已将 FL-40");
    }
  });

  test("shows the note once for-owner marks it, without the marker", () => {
    const html = chat(opened(automation, [forOwner(), text(glued)]));
    expect(count(html, ANSWER)).toBe(1);
    expect(html).toContain("已将 FL-40 的 official 步骤更新为 todo 并设置提醒。");
    expect(html).not.toContain("[no-reply]");
  });

  test("keeps real answers, normal prose, code and user text untouched", () => {
    const answer = chat(opened(automation, [text("FL-40 is blocked on the review.")]));
    expect(count(answer, ANSWER)).toBe(1);
    expect(answer).toContain("FL-40 is blocked on the review.");
    for (const content of ["[no-reply] extra words", "[no-reply]\n\nBut this is for you.", "```\n[no-reply]已将\n```"]) {
      expect(chat(opened(automation, [text(content)]))).toContain("[no-reply]");
    }
    const userTurn = opened(undefined, [text("已回复")]);
    userTurn.turn.userMessage = glued;
    expect(chat(userTurn)).toContain("已将 FL-40 的 official 步骤更新为 todo 并设置提醒。");
  });

  test("flow and timer wakes never flash the raw glued marker while streaming", () => {
    for (const source of [flow, timer]) {
      const html = chat(opened(source, [text("[no-reply]已将 FL-40 的步骤", true)], true));
      expect(html).not.toContain("[no-reply]");
    }
  });
});

describe("when the server didn't say", () => {
  test("a message without a mark is as before", () => {
    shows(chat(opened(wrote(), [text("Told TH-7.")])), "Told TH-7.");
    shows(chat(opened(update(undefined, "completed"), [text("Wave 1."), steer(wrote()), tool(), text("Wave 2.")])), "Wave 1.", "Wave 2.");
    // One unmarked message among routine ones.
    shows(chat(opened(wrote("routine"), [text("Told TH-7."), steer(wrote()), text("Told TH-8.")])), "Told TH-8.");
  });

  test("the captain's answer to a crew's file shows, without a row for the file", () => {
    const t = opened(wrote("routine"), [text("Thanks.")]);
    t.turn.attachments = [{ id: "a1", kind: "file", name: "report.pdf", path: "/tmp/report.pdf" }];
    shows(chat(t), "Thanks.");
  });

  test("a failed turn of the captain shows its words and its error, without the routine message", () => {
    const t = opened(wrote("routine"), [text("Looking.")]);
    Object.assign(t.turn, { status: "failed", errorMessage: "boom" });
    const html = chat(t);
    for (const shown of ["Looking.", "boom"]) expect(html).toContain(shown);
    expect(html).not.toContain(ROW);
  });
});

describe("a person's words", () => {
  test("in a person's turn everything is as before", () => {
    const html = chat(opened(undefined, [text("On it."), steer(wrote("routine")), tool(), text("Merged.")]));
    shows(html, "On it.", "Merged.");
    expect(html).toContain("How is it going?");
  });

  test("nothing is hidden in a turn where somebody wrote, also not what came before", () => {
    const html = chat(opened(wrote("routine"), [text("Told TH-7."), steer(undefined), text("Two of three are merged."), steer(wrote("routine")), text("The third one too.")]));
    shows(html, "Told TH-7.", "Two of three are merged.", "The third one too.");
    expect(html).toContain("and now?");
    expect(html).not.toContain(EARLIER);
  });
});

describe("while the turn runs", () => {
  test("nothing shows, not even that the captain works", () => {
    for (const source of [wrote("routine"), wrote("done"), update("done", "completed"), timer]) {
      for (const blocks of [[], [tool()], [text("Looking at", true)], [text("Note."), tool({ status: "running" })], [forOwner(), text("It is 7", true)]]) nothing(chat(opened(source, blocks, true)));
    }
  });

  test("a finished answer to a finished job shows, and stays while the captain goes on", () => {
    const html = chat(opened(wrote("done"), [tool(), text("PR 321 is merged."), steer(wrote("routine")), text("Told", true)], true));
    shows(html, "PR 321 is merged.");
    expect(html).not.toContain(LIVE);
  });

  test("a person who writes sees the captain work and answer", () => {
    const blocks = [text("Told TH-7."), steer(undefined)];
    expect(chat(opened(wrote("routine"), blocks, true))).toContain(LIVE);
    shows(chat(opened(wrote("routine"), [...blocks, text("Two of", true)], true)), "Told TH-7.", "Two of");
  });

  test("without a mark it is as before", () => {
    expect(chat(opened(wrote(), [tool()], true))).toContain(LIVE);
  });
});

describe("messages that stay away can be read", () => {
  const routine = (words: string) => opened(wrote("routine"), [text("Note."), tool(), text(words)]);
  test("one line above the next message says how many there are", () => {
    const html = chat(routine("Told TH-7 to restack."), opened(wrote("routine"), [text("[no-reply]")]), routine("CI is red on main."), opened(undefined, [text("All good.")]));
    expect(count(html, EARLIER)).toBe(1);
    expect(html.replace(/<[^>]+>/g, "")).toContain("2 earlier updates");
    expect(html.indexOf(EARLIER)).toBeLessThan(html.indexOf("How is it going?"));
    expect(html).not.toContain("Note.");
  });

  test("above the word on a failed crew too, and one is one", () => {
    const html = chat(routine("Told TH-7."), opened(update("done", "failed"), [text("TH-1 stopped.")]));
    expect(html.replace(/<[^>]+>/g, "")).toContain("1 earlier update");
    expect(html.replace(/<[^>]+>/g, "")).not.toContain("updates");
  });

  test("no line when there is nothing to read, and none before the next message comes", () => {
    expect(chat(opened(wrote("routine"), [text("Note."), tool(), text("[no-reply]")]), opened(undefined, [text("All good.")]))).not.toContain(EARLIER);
    expect(chat(opened(undefined, [text("All good.")]), routine("Told TH-7."))).not.toContain(EARLIER);
    expect(chat(opened(wrote(), [text("Told TH-7.")]), opened(undefined, [text("All good.")]))).not.toContain(EARLIER);
  });

  const lines = (html: string) => (html.replace(/<[^>]+>/g, "|").match(/\d+ earlier updates?/g) ?? []);
  test("also in a turn that shows something later (review of #362, M1)", () => {
    for (const next of [update("done", "completed"), wrote()]) {
      const html = chat(opened(wrote("routine"), [text("Told TH-7."), steer(next), tool(), text("All are merged.")]));
      expect(lines(html)).toEqual(["1 earlier update"]);
      expect(html.indexOf(EARLIER)).toBeLessThan(html.indexOf("All are merged."));
      expect(html).not.toContain("Told TH-7.");
    }
  });

  test("also above the word on a failed crew in the same turn", () => {
    const html = chat(routine("One."), opened(wrote("routine"), [text("Two."), steer(update("done", "failed")), text("TH-1 stopped.")]));
    expect(lines(html)).toEqual(["2 earlier updates"]);
    expect(html.indexOf(EARLIER)).toBeLessThan(html.indexOf("TH-1 stopped."));
  });

  test("one line for the turns above and the start of this one, and one for its end", () => {
    const html = chat(
      routine("One."),
      opened(wrote("routine"), [text("Two."), steer(update("done", "completed")), text("All are merged."), steer(wrote("routine")), text("[no-reply]"), steer(wrote("routine")), text("Three.")]),
      opened(undefined, [text("Yes.")]),
    );
    expect(lines(html)).toEqual(["2 earlier updates", "1 earlier update"]);
    expect(html.indexOf(EARLIER)).toBeLessThan(html.indexOf("All are merged."));
    expect(html.lastIndexOf(EARLIER)).toBeGreaterThan(html.indexOf("All are merged."));
    expect(html.lastIndexOf(EARLIER)).toBeLessThan(html.indexOf("How is it going?"));
  });

  test("a message below a line starts a new group, with its own name", () => {
    const html = chat(opened(undefined, [text("On it.")]), opened(wrote("routine"), [text("Told TH-7."), steer(update("done", "completed")), text("All are merged.")]));
    expect(lines(html)).toEqual(["1 earlier update"]);
    expect(count(html, '<span class="min-w-0 truncate font-medium text-muted-foreground-2">aaa</span>')).toBe(2);
  });

  test("each run has its own line", () => {
    const html = chat(routine("One."), opened(undefined, [text("Yes.")]), routine("Two."), routine("Three."), opened(undefined, [text("No.")]));
    expect(count(html, EARLIER)).toBe(2);
  });
});
