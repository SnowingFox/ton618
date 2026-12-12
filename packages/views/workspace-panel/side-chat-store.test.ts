import { beforeEach, describe, expect, test } from "bun:test";
import {
  SIDE_CHAT_MAX_PER_THREAD,
  buildSideChatPrompt,
  deriveSideChatTitle,
  getSideChatStore,
  partializeSideChatState,
  sanitizePersistedSideChats,
  sendSideChatQuestion,
  type SideChatApiLike,
  type SideChatMessage,
} from "./side-chat-store";

describe("side-chat-store", () => {
  beforeEach(() => {
    getSideChatStore().resetAll();
  });

  test("createSideChat derives a clean truncated title and isolates threads", () => {
    const store = getSideChatStore();
    const c1 = store.createSideChat("th-1", "询问这是什么");
    const c2 = store.createSideChat("th-2");

    expect(c1.title).toBe("询问这是什么");
    expect(c2.title).toBe("Side chat");
    expect(getSideChatStore().byThread["th-1"]).toHaveLength(1);
    expect(getSideChatStore().byThread["th-2"]).toHaveLength(1);
    expect(deriveSideChatTitle("a".repeat(40), 12)).toBe(`${"a".repeat(11)}…`);
  });

  test("appendMessage derives title on first user prompt for untitled chats and updates live", () => {
    const store = getSideChatStore();
    const chat = store.createSideChat("th-1");
    expect(chat.title).toBe("Side chat");

    const userMsg = store.appendMessage("th-1", chat.id, {
      role: "user",
      content: "Why did CI fail?",
      status: "done",
    });
    const pendingMsg = store.appendMessage("th-1", chat.id, {
      role: "assistant",
      content: "",
      status: "pending",
    });
    expect(userMsg).not.toBeNull();
    expect(pendingMsg).not.toBeNull();

    store.updateMessage("th-1", chat.id, pendingMsg!.id, {
      content: "Missing env var.",
      model: "anthropic/claude-sonnet-5-5",
      durationMs: 1200,
      status: "done",
    });

    const updated = getSideChatStore().byThread["th-1"]?.[0]!;
    expect(updated.title).toBe("Why did CI fail?");
    expect(updated.messages).toHaveLength(2);
    expect(updated.messages[1]?.content).toBe("Missing env var.");
    expect(updated.messages[1]?.durationMs).toBe(1200);
  });

  test("buildSideChatPrompt carries prior completed turns and ignores pending/error messages", () => {
    const prior: SideChatMessage[] = [
      { id: "1", role: "user", content: "What port?", status: "done", createdAt: "t1" },
      { id: "2", role: "assistant", content: "5438", status: "done", createdAt: "t2" },
      { id: "3", role: "assistant", content: "", status: "error", error: "fail", createdAt: "t3" },
    ];
    expect(buildSideChatPrompt([], "First?")).toBe("First?");
    const followUp = buildSideChatPrompt(prior, "And Redis?");
    expect(followUp).toContain("User: What port?");
    expect(followUp).toContain("Assistant: 5438");
    expect(followUp).toContain("Follow-up question: And Redis?");
    expect(followUp).not.toContain("fail");
  });

  test("sendSideChatQuestion updates assistant message on resolve and error", async () => {
    const store = getSideChatStore();
    const chat = store.createSideChat("th-1", "Check db");
    const calls: string[] = [];

    const okApi: SideChatApiLike = {
      async askBtw(_tid, { question }) {
        calls.push(question);
        return {
          id: "btw-1",
          threadId: "th-1",
          question,
          answer: "Postgres is on 5438.",
          model: "anthropic/claude-sonnet-5-5",
          durationMs: 850,
          createdAt: new Date().toISOString(),
        };
      },
    };

    await sendSideChatQuestion(okApi, "th-1", chat.id, "Check db");
    let snap = getSideChatStore().byThread["th-1"]?.[0]!;
    expect(snap.messages).toHaveLength(2);
    expect(snap.messages[1]?.status).toBe("done");
    expect(snap.messages[1]?.content).toBe("Postgres is on 5438.");

    const failApi: SideChatApiLike = {
      async askBtw(_tid, { question }) {
        calls.push(question);
        throw new Error("Upstream timeout");
      },
    };
    await sendSideChatQuestion(failApi, "th-1", chat.id, "Follow up?");
    snap = getSideChatStore().byThread["th-1"]?.[0]!;
    expect(snap.messages).toHaveLength(4);
    expect(snap.messages[3]?.status).toBe("error");
    expect(snap.messages[3]?.error).toBe("Upstream timeout");
    expect(calls[1]).toContain("Postgres is on 5438.");
    expect(calls[1]).toContain("Follow-up question: Follow up?");
  });

  test("deleteSideChat and persistence sanitization cap entries and mark stale pending as error", () => {
    const store = getSideChatStore();
    for (let i = 0; i < SIDE_CHAT_MAX_PER_THREAD + 3; i += 1) {
      store.createSideChat("th-1", `Q ${i}`);
    }
    expect(getSideChatStore().byThread["th-1"]).toHaveLength(SIDE_CHAT_MAX_PER_THREAD);

    const firstId = getSideChatStore().byThread["th-1"]![0]!.id;
    store.deleteSideChat("th-1", firstId);
    expect(getSideChatStore().byThread["th-1"]).toHaveLength(SIDE_CHAT_MAX_PER_THREAD - 1);

    const partial = partializeSideChatState(getSideChatStore().byThread);
    expect(partial.byThread["th-1"]).toHaveLength(SIDE_CHAT_MAX_PER_THREAD - 1);

    const sanitized = sanitizePersistedSideChats({
      byThread: {
        "th-9": [
          {
            id: "side-1",
            threadId: "th-9",
            title: "Test",
            messages: [
              { id: "m1", role: "assistant", content: "", status: "pending", createdAt: "t" },
              { id: "bad", role: "system", content: "x" },
            ],
          },
          "junk",
        ],
      },
    });
    expect(sanitized["th-9"]).toHaveLength(1);
    expect(sanitized["th-9"]?.[0]?.messages).toHaveLength(1);
    expect(sanitized["th-9"]?.[0]?.messages[0]?.status).toBe("error");
  });
});
