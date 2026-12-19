import { beforeEach, describe, expect, test } from "bun:test";
import type { BtwQuestionInput, TurnAttachment } from "@galaxia/core";
import {
  IMAGE_ONLY_QUESTION,
  SIDE_CHAT_MAX_PER_THREAD,
  SIDE_CHAT_PERSIST_IMAGE_BUDGET,
  buildSideChatPrompt,
  buildSideChatRequest,
  retrySideChatAnswer,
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

  describe("image attachments", () => {
    const image = (id: string, bytes = 64): TurnAttachment => ({
      id,
      kind: "image",
      name: `${id}.png`,
      mimeType: "image/png",
      dataUrl: `data:image/png;base64,${"A".repeat(bytes)}`,
      size: bytes,
    });

    function recordingApi(answer = "A red square.", fail = false) {
      const calls: BtwQuestionInput[] = [];
      const api: SideChatApiLike = {
        async askBtw(threadId, input) {
          calls.push(input);
          if (fail) throw new Error("boom");
          return {
            id: "btw",
            threadId,
            question: input.question,
            answer,
            createdAt: new Date().toISOString(),
          };
        },
      };
      return { api, calls };
    }

    test("buildSideChatRequest sends uploads only and omits attachments when there are none", () => {
      const mention: TurnAttachment = { id: "m", kind: "mention", name: "a.ts", path: "src/a.ts" };
      const skill: TurnAttachment = { id: "s", kind: "skill", name: "tdd" };
      const req = buildSideChatRequest([], "What is this?", [image("i1"), mention, skill]);
      expect(req).toEqual({ question: "What is this?", attachments: [image("i1")] });
      expect(buildSideChatRequest([], "Plain?")).toEqual({ question: "Plain?" });
      expect("attachments" in buildSideChatRequest([], "Plain?", [])).toBe(false);
    });

    test("an image-only question gets a default prompt", () => {
      expect(buildSideChatRequest([], "  ", [image("i1")]).question).toBe(IMAGE_ONLY_QUESTION);
    });

    test("sendSideChatQuestion posts the images to /btw and keeps them on the user message", async () => {
      const chat = getSideChatStore().createSideChat("th-img");
      const { api, calls } = recordingApi();
      await sendSideChatQuestion(api, "th-img", chat.id, "What is in this screenshot?", [
        image("i1"),
        image("i2"),
      ]);

      expect(calls).toHaveLength(1);
      expect(calls[0]?.question).toBe("What is in this screenshot?");
      expect(calls[0]?.attachments?.map((a) => a.id)).toEqual(["i1", "i2"]);
      expect(calls[0]?.attachments?.[0]?.dataUrl).toBe(image("i1").dataUrl);

      const msgs = getSideChatStore().byThread["th-img"]![0]!.messages;
      expect(msgs[0]?.role).toBe("user");
      expect(msgs[0]?.attachments?.map((a) => a.name)).toEqual(["i1.png", "i2.png"]);
      expect(msgs[1]?.content).toBe("A red square.");
    });

    test("an image-only send is allowed, titles the chat after the image and notes it in follow-ups", async () => {
      const chat = getSideChatStore().createSideChat("th-img");
      const { api, calls } = recordingApi();
      await sendSideChatQuestion(api, "th-img", chat.id, "", [image("only")]);
      expect(calls[0]?.question).toBe(IMAGE_ONLY_QUESTION);
      const snap = getSideChatStore().byThread["th-img"]![0]!;
      expect(snap.title).toBe("only.png");
      expect(snap.messages[0]?.content).toBe("");

      await sendSideChatQuestion(api, "th-img", chat.id, "And the colour?");
      expect(calls[1]?.attachments).toBeUndefined();
      expect(calls[1]?.question).toContain("[1 image attached]");
      expect(calls[1]?.question).toContain("Follow-up question: And the colour?");
    });

    test("an empty send with no images is a no-op", async () => {
      const chat = getSideChatStore().createSideChat("th-img");
      const { api, calls } = recordingApi();
      await sendSideChatQuestion(api, "th-img", chat.id, "   ", []);
      expect(calls).toHaveLength(0);
      expect(getSideChatStore().byThread["th-img"]![0]!.messages).toHaveLength(0);
    });

    test("retry re-sends the failed question with its images", async () => {
      const chat = getSideChatStore().createSideChat("th-img");
      const failing = recordingApi("", true);
      await sendSideChatQuestion(failing.api, "th-img", chat.id, "Why red?", [image("i1")]);
      const errMsg = getSideChatStore().byThread["th-img"]![0]!.messages[1]!;
      expect(errMsg.status).toBe("error");

      const ok = recordingApi("Because.");
      expect(await retrySideChatAnswer(ok.api, "th-img", chat.id, errMsg.id)).toBe(true);
      expect(ok.calls[0]).toEqual({ question: "Why red?", attachments: [image("i1")] });
      const after = getSideChatStore().byThread["th-img"]![0]!.messages;
      expect(after).toHaveLength(2);
      expect(after[1]?.status).toBe("done");
      expect(after[1]?.content).toBe("Because.");
    });

    test("retry refuses when the image pixels are gone from storage", async () => {
      const chat = getSideChatStore().createSideChat("th-img");
      getSideChatStore().appendMessage("th-img", chat.id, {
        role: "user",
        content: "q",
        attachments: [{ ...image("i1"), dataUrl: undefined }],
        status: "done",
      });
      const err = getSideChatStore().appendMessage("th-img", chat.id, {
        role: "assistant",
        content: "",
        status: "error",
      })!;
      const { api, calls } = recordingApi();
      expect(await retrySideChatAnswer(api, "th-img", chat.id, err.id)).toBe(false);
      expect(calls).toHaveLength(0);
    });

    test("retry resends an uploaded image by blobId, but not a bare stored URL (TON-87)", async () => {
      const chat = getSideChatStore().createSideChat("th-img");
      const uploaded: TurnAttachment = {
        id: "u1",
        blobId: "att-blob-1",
        kind: "image",
        name: "image.png",
        mimeType: "image/png",
        dataUrl: "http://127.0.0.1:8618/api/attachments/att-blob-1",
      };
      getSideChatStore().appendMessage("th-img", chat.id, { role: "user", content: "q", attachments: [uploaded], status: "done" });
      const err = getSideChatStore().appendMessage("th-img", chat.id, { role: "assistant", content: "", status: "error" })!;
      const ok = recordingApi("A blue circle.");
      expect(await retrySideChatAnswer(ok.api, "th-img", chat.id, err.id)).toBe(true);
      expect(ok.calls[0]?.attachments?.[0]?.blobId).toBe("att-blob-1");

      // A stored compact URL with no blobId and no inline bytes is a reference the client can't
      // vouch for: refuse instead of sending a URL the server would try to decode.
      const chat2 = getSideChatStore().createSideChat("th-img2");
      getSideChatStore().appendMessage("th-img2", chat2.id, {
        role: "user",
        content: "q",
        attachments: [{ id: "s1", kind: "image", name: "image.png", dataUrl: "/api/threads/t/attachments/s1" }],
        status: "done",
      });
      const err2 = getSideChatStore().appendMessage("th-img2", chat2.id, { role: "assistant", content: "", status: "error" })!;
      const none = recordingApi();
      expect(await retrySideChatAnswer(none.api, "th-img2", chat2.id, err2.id)).toBe(false);
      expect(none.calls).toHaveLength(0);
    });

    test("persistence keeps the newest image pixels within budget and sanitizes attachments", () => {
      const big = Math.floor(SIDE_CHAT_PERSIST_IMAGE_BUDGET * 0.6);
      const chat = getSideChatStore().createSideChat("th-img");
      for (const id of ["old", "new"]) {
        getSideChatStore().appendMessage("th-img", chat.id, {
          role: "user",
          content: id,
          attachments: [image(id, big)],
          status: "done",
        });
      }
      const persisted = partializeSideChatState(getSideChatStore().byThread);
      const msgs = persisted.byThread["th-img"]![0]!.messages;
      expect(msgs[0]?.attachments?.[0]?.dataUrl).toBeUndefined();
      expect(msgs[0]?.attachments?.[0]?.name).toBe("old.png");
      expect(msgs[1]?.attachments?.[0]?.dataUrl).toBe(image("new", big).dataUrl);
      // The live store is untouched.
      expect(getSideChatStore().byThread["th-img"]![0]!.messages[0]?.attachments?.[0]?.dataUrl).toBeDefined();

      const restored = sanitizePersistedSideChats({
        byThread: {
          "th-img": [
            {
              id: "side-x",
              messages: [
                {
                  id: "u1",
                  role: "user",
                  content: "q",
                  attachments: [
                    image("ok"),
                    { id: "js", kind: "image", name: "x", dataUrl: "javascript:alert(1)" },
                    { id: "sk", kind: "skill", name: "tdd" },
                    "junk",
                  ],
                },
              ],
            },
          ],
        },
      });
      const atts = restored["th-img"]![0]!.messages[0]!.attachments!;
      expect(atts.map((a) => a.id)).toEqual(["ok", "js"]);
      expect(atts[1]?.dataUrl).toBeUndefined();
    });
  });
});
