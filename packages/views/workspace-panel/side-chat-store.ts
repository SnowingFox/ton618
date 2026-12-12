import {
  createCoreZustandStorage,
  type BtwAnswer,
  type BtwQuestionInput,
} from "@ton618/core";
import { useStore } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createStore } from "zustand/vanilla";

export const SIDE_CHAT_PERSIST_KEY = "ton618.side-chats";
export const SIDE_CHAT_MAX_PER_THREAD = 20;
export const SIDE_CHAT_MAX_THREADS = 100;
export const SIDE_CHAT_MAX_MESSAGES = 60;

export interface SideChatMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
  model?: string;
  durationMs?: number;
  status?: "pending" | "done" | "error";
  error?: string;
  createdAt: string;
}

export interface SideChat {
  id: string;
  threadId: string;
  title: string;
  messages: SideChatMessage[];
  createdAt: string;
  updatedAt: string;
}

export type SideChatMessageInput = Omit<SideChatMessage, "id" | "createdAt"> & {
  id?: string;
  createdAt?: string;
};

let seqCounter = 0;

function newId(prefix: string): string {
  seqCounter += 1;
  return `${prefix}_${Date.now().toString(36)}_${seqCounter.toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
}

/** Short tab title derived from the first question in a side chat. */
export function deriveSideChatTitle(question?: string, maxLength = 32): string {
  const clean = (question ?? "").replace(/\s+/g, " ").trim();
  if (!clean) return "Side chat";
  return clean.length > maxLength ? `${clean.slice(0, maxLength - 1)}…` : clean;
}

/**
 * Format a side-chat follow-up prompt so `api.askBtw` retains prior Q&A context
 * inside the side thread without ever touching or interrupting the main turn.
 */
export function buildSideChatPrompt(
  priorMessages: readonly SideChatMessage[],
  nextQuestion: string,
): string {
  const cleanQuestion = nextQuestion.trim();
  const completed = priorMessages.filter(
    (m) =>
      m.status !== "pending" &&
      m.status !== "error" &&
      m.content.trim().length > 0,
  );
  if (completed.length === 0) return cleanQuestion;

  // Keep the most recent 12 messages (6 Q&A exchanges), clipping very long responses.
  const recent = completed.slice(-12);
  const lines = recent.map((m) => {
    const label = m.role === "user" ? "User" : "Assistant";
    const text =
      m.content.length > 1600
        ? `${m.content.slice(0, 1600)}…`
        : m.content;
    return `${label}: ${text}`;
  });
  return [
    "Previous side-chat exchange (for continuity):",
    ...lines,
    "",
    `Follow-up question: ${cleanQuestion}`,
  ].join("\n");
}

export interface PersistedSideChatState {
  byThread: Record<string, SideChat[]>;
}

export function partializeSideChatState(
  byThread: Record<string, SideChat[]>,
): PersistedSideChatState {
  const entries = Object.entries(byThread).filter(
    ([threadId, list]) => Boolean(threadId) && Array.isArray(list) && list.length > 0,
  );
  const kept = entries.slice(Math.max(0, entries.length - SIDE_CHAT_MAX_THREADS));
  const out: Record<string, SideChat[]> = {};
  for (const [threadId, list] of kept) {
    out[threadId] = list.slice(-SIDE_CHAT_MAX_PER_THREAD).map((chat) => ({
      ...chat,
      messages: chat.messages.slice(-SIDE_CHAT_MAX_MESSAGES),
    }));
  }
  return { byThread: out };
}

function sanitizeMessage(raw: unknown): SideChatMessage | null {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const r = raw as Record<string, unknown>;
  if (typeof r.id !== "string" || !r.id) return null;
  if (r.role !== "user" && r.role !== "assistant") return null;
  const status =
    r.status === "pending"
      ? "error"
      : r.status === "done" || r.status === "error"
        ? r.status
        : undefined;
  return {
    id: r.id,
    role: r.role,
    content: typeof r.content === "string" ? r.content : "",
    model: typeof r.model === "string" ? r.model : undefined,
    durationMs: typeof r.durationMs === "number" ? r.durationMs : undefined,
    status,
    error:
      r.status === "pending"
        ? "Interrupted before an answer arrived"
        : typeof r.error === "string"
          ? r.error
          : undefined,
    createdAt:
      typeof r.createdAt === "string" && r.createdAt
        ? r.createdAt
        : new Date().toISOString(),
  };
}

function sanitizeChat(raw: unknown, threadId: string): SideChat | null {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const r = raw as Record<string, unknown>;
  if (typeof r.id !== "string" || !r.id) return null;
  const now = new Date().toISOString();
  const messages = Array.isArray(r.messages)
    ? r.messages
        .map(sanitizeMessage)
        .filter((m): m is SideChatMessage => m !== null)
        .slice(-SIDE_CHAT_MAX_MESSAGES)
    : [];
  return {
    id: r.id,
    threadId: typeof r.threadId === "string" && r.threadId ? r.threadId : threadId,
    title:
      typeof r.title === "string" && r.title.trim() ? r.title.trim() : "Side chat",
    messages,
    createdAt: typeof r.createdAt === "string" && r.createdAt ? r.createdAt : now,
    updatedAt: typeof r.updatedAt === "string" && r.updatedAt ? r.updatedAt : now,
  };
}

export function sanitizePersistedSideChats(
  value: unknown,
): Record<string, SideChat[]> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const byThread = (value as { byThread?: unknown }).byThread;
  if (!byThread || typeof byThread !== "object" || Array.isArray(byThread)) return {};
  const out: Record<string, SideChat[]> = {};
  const entries = Object.entries(byThread as Record<string, unknown>).slice(
    -SIDE_CHAT_MAX_THREADS,
  );
  for (const [threadId, rawList] of entries) {
    if (!threadId || !Array.isArray(rawList)) continue;
    const clean = rawList
      .map((item) => sanitizeChat(item, threadId))
      .filter((c): c is SideChat => c !== null)
      .slice(-SIDE_CHAT_MAX_PER_THREAD);
    if (clean.length > 0) out[threadId] = clean;
  }
  return out;
}

export interface SideChatStore {
  byThread: Record<string, SideChat[]>;
  createSideChat: (threadId: string, initialQuestion?: string) => SideChat;
  appendMessage: (
    threadId: string,
    sideId: string,
    msg: SideChatMessageInput,
  ) => SideChatMessage | null;
  updateMessage: (
    threadId: string,
    sideId: string,
    msgId: string,
    patch: Partial<Omit<SideChatMessage, "id">>,
  ) => void;
  clearMessages: (threadId: string, sideId: string) => void;
  deleteSideChat: (threadId: string, sideId: string) => void;
  resetAll: () => void;
}

const EMPTY_SIDE_CHATS: readonly SideChat[] = [];

const sideChatStore = createStore<SideChatStore>()(
  persist(
    (set, get) => ({
      byThread: {},

      createSideChat: (threadId, initialQuestion) => {
        const now = new Date().toISOString();
        const chat: SideChat = {
          id: newId("side"),
          threadId,
          title: deriveSideChatTitle(initialQuestion),
          messages: [],
          createdAt: now,
          updatedAt: now,
        };
        const byThread = get().byThread;
        const prevList = byThread[threadId] ?? [];
        const nextList = [...prevList, chat].slice(-SIDE_CHAT_MAX_PER_THREAD);
        const { [threadId]: _old, ...rest } = byThread;
        set({ byThread: { ...rest, [threadId]: nextList } });
        return chat;
      },

      appendMessage: (threadId, sideId, input) => {
        const byThread = get().byThread;
        const list = byThread[threadId];
        if (!list) return null;
        const idx = list.findIndex((c) => c.id === sideId);
        if (idx === -1) return null;
        const now = input.createdAt ?? new Date().toISOString();
        const msg: SideChatMessage = {
          id: input.id ?? newId("smsg"),
          role: input.role,
          content: input.content,
          model: input.model,
          durationMs: input.durationMs,
          status: input.status,
          error: input.error,
          createdAt: now,
        };
        const prevChat = list[idx]!;
        const shouldDeriveTitle =
          prevChat.title === "Side chat" &&
          msg.role === "user" &&
          msg.content.trim().length > 0;
        const updatedChat: SideChat = {
          ...prevChat,
          title: shouldDeriveTitle ? deriveSideChatTitle(msg.content) : prevChat.title,
          messages: [...prevChat.messages, msg].slice(-SIDE_CHAT_MAX_MESSAGES),
          updatedAt: now,
        };
        const nextList = list.map((c, i) => (i === idx ? updatedChat : c));
        const { [threadId]: _old, ...rest } = byThread;
        set({ byThread: { ...rest, [threadId]: nextList } });
        return msg;
      },

      updateMessage: (threadId, sideId, msgId, patch) => {
        const byThread = get().byThread;
        const list = byThread[threadId];
        if (!list) return;
        const idx = list.findIndex((c) => c.id === sideId);
        if (idx === -1) return;
        const prevChat = list[idx]!;
        let changed = false;
        const nextMessages = prevChat.messages.map((m) => {
          if (m.id !== msgId) return m;
          changed = true;
          return { ...m, ...patch };
        });
        if (!changed) return;
        const updatedChat: SideChat = {
          ...prevChat,
          messages: nextMessages,
          updatedAt: new Date().toISOString(),
        };
        const nextList = list.map((c, i) => (i === idx ? updatedChat : c));
        set({ byThread: { ...byThread, [threadId]: nextList } });
      },

      clearMessages: (threadId, sideId) => {
        const byThread = get().byThread;
        const list = byThread[threadId];
        if (!list) return;
        const idx = list.findIndex((c) => c.id === sideId);
        if (idx === -1) return;
        const prevChat = list[idx]!;
        if (prevChat.messages.length === 0) return;
        const nextList = list.map((c, i) =>
          i === idx
            ? { ...c, messages: [], updatedAt: new Date().toISOString() }
            : c,
        );
        set({ byThread: { ...byThread, [threadId]: nextList } });
      },

      deleteSideChat: (threadId, sideId) => {
        const byThread = get().byThread;
        const list = byThread[threadId];
        if (!list) return;
        const nextList = list.filter((c) => c.id !== sideId);
        if (nextList.length === list.length) return;
        if (nextList.length === 0) {
          const { [threadId]: _removed, ...rest } = byThread;
          set({ byThread: rest });
        } else {
          set({ byThread: { ...byThread, [threadId]: nextList } });
        }
      },

      resetAll: () => {
        if (Object.keys(get().byThread).length === 0) return;
        set({ byThread: {} });
      },
    }),
    {
      name: SIDE_CHAT_PERSIST_KEY,
      version: 1,
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state): PersistedSideChatState =>
        partializeSideChatState(state.byThread),
      merge: (persisted, current) => ({
        ...current,
        byThread: {
          ...sanitizePersistedSideChats(persisted),
          ...current.byThread,
        },
      }),
    },
  ),
);

export function getSideChatStore(): SideChatStore {
  return sideChatStore.getState();
}

export function useSideChatStore<T>(selector: (store: SideChatStore) => T): T {
  return useStore(sideChatStore, selector);
}

export function useThreadSideChats(threadId: string | undefined): readonly SideChat[] {
  return useSideChatStore((s) =>
    threadId ? (s.byThread[threadId] ?? EMPTY_SIDE_CHATS) : EMPTY_SIDE_CHATS,
  );
}

export function useSideChat(
  threadId: string | undefined,
  sideId: string | undefined,
): SideChat | undefined {
  return useSideChatStore((s) => {
    if (!threadId || !sideId) return undefined;
    return s.byThread[threadId]?.find((c) => c.id === sideId);
  });
}

export interface SideChatApiLike {
  askBtw(threadId: string, input: BtwQuestionInput): Promise<BtwAnswer>;
}

/**
 * Append user + pending assistant messages to a side chat and ask `api.askBtw`,
 * updating the assistant message live on resolve or error. Never touches the main turn.
 */
export async function sendSideChatQuestion(
  api: SideChatApiLike,
  threadId: string,
  sideId: string,
  question: string,
): Promise<void> {
  const trimmed = question.trim();
  if (!trimmed) return;
  const store = getSideChatStore();
  const existing = store.byThread[threadId]?.find((c) => c.id === sideId);
  const priorMessages = existing ? [...existing.messages] : [];
  const prompt = buildSideChatPrompt(priorMessages, trimmed);

  store.appendMessage(threadId, sideId, {
    role: "user",
    content: trimmed,
    status: "done",
  });
  const pending = store.appendMessage(threadId, sideId, {
    role: "assistant",
    content: "",
    status: "pending",
  });
  if (!pending) return;

  try {
    const res = await api.askBtw(threadId, { question: prompt });
    getSideChatStore().updateMessage(threadId, sideId, pending.id, {
      content: res.answer,
      model: res.model,
      durationMs: res.durationMs,
      status: "done",
      error: undefined,
    });
  } catch (err: unknown) {
    const msg =
      err instanceof Error ? err.message : "Couldn't answer side question";
    getSideChatStore().updateMessage(threadId, sideId, pending.id, {
      status: "error",
      error: msg,
    });
  }
}
