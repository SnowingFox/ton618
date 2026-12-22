/**
 * The real composer with the thread page's real send, steer and `/side` hooks, the queued-message
 * list, one sent message that can be edited and the new-thread palette, for the pasted chip tests
 * in a real browser (TON-220). HTTP is mocked by the test; `window.pasteFixture` drives the rest.
 */
import * as React from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import {
  CoreProvider,
  createDefaultQueryClient,
  resetClientStateForAuthChange,
  syncAuthIdentityToClientState,
  useComposerStore,
  useThreadStreamStore,
  useWorkspaceStore,
  type AuthMe,
  type ExecutionTarget,
  type Thread,
  type ThreadDetail,
  type TurnRecord,
} from "@ton618/core";
import { Toaster, TooltipProvider } from "@ton618/ui";
import { MemoryRouter } from "react-router-dom";
import { NavigationProvider } from "../../navigation";
import { SteerQueue } from "../../thread/steer-queue";
import { TurnUserPrompt } from "../../thread/turn-user-prompt";
import { useThreadSend } from "../../thread/use-thread-send";
import { useThreadSteerQueue } from "../../thread/use-thread-steer-queue";
import { useThreadWorkspaceActions } from "../../thread/use-thread-workspace-actions";
import { NewThreadPalette, openNewThreadPalette } from "../../threads/new-thread-palette";
import { ComposerCard } from "../composer-card";

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false, staleTime: Infinity } });
/** The server says who this is. */
const signIn = (userId: string) =>
  syncAuthIdentityToClientState({ kind: "user", userId, signedIn: true } as AuthMe, queryClient);
signIn(useWorkspaceStore.getState().lastUserId ?? "u-1");
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const navigation = {
  pathname: "/threads/th-1",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};
const noop = () => undefined;
const questionRouting = { answerAsOther: false, submitText: () => false };
const LIVE_TURN = "turn-live";

function detailOf(id: string, running: boolean): ThreadDetail {
  const base = { harness: "claude-code", modelKey: "m", routeId: "r" };
  const thread = { ...base, id, code: id, title: id, targetId: "t1", cwd: "/repo", status: running ? "running" : "idle" };
  const live = { ...base, id: LIVE_TURN, threadId: id, userMessage: "go", status: "running", startedAt: new Date().toISOString() };
  return {
    thread: thread as Thread,
    turns: running ? [live as TurnRecord] : [],
    blocks: [],
    latestSeq: 1,
    liveActive: running,
    activeTurnId: running ? LIVE_TURN : undefined,
  } as ThreadDetail;
}

function ThreadView({ threadId, running }: { threadId: string; running: boolean }): React.JSX.Element {
  const detail = React.useMemo(() => detailOf(threadId, running), [threadId, running]);
  React.useLayoutEffect(() => {
    if (running) useThreadStreamStore.getState().hydrate(threadId, detail);
  }, [threadId, running, detail]);
  const stream = useThreadStreamStore((s) => s.threads[threadId]);
  const activeTurnId = stream?.activeTurnId ?? null;
  const send = useThreadSend({
    threadId, detail, targets: [], activeTurnId, chatRoomViewerId: undefined, questionRouting,
  });
  const steer = useThreadSteerQueue({
    threadId, detail, detailFetching: false, stream, activeTurnId, activeTurnOwner: undefined,
    isStreaming: running, hasChatRoom: false, chatRoomViewerId: undefined, questionRouting,
    sendMessage: send.sendMessage,
    enqueueLocalPending: send.enqueueLocalPending,
  });
  const actions = useThreadWorkspaceActions({
    threadId, thread: detail.thread, isBot: false, readOnly: false, effectiveCwd: "/repo", filesCwd: "/repo",
    panelDefaults: {}, attachments: [], subagentPanelActive: false, openWorkspacePanel: noop, closeRightPanel: noop,
  });
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const attachments = useComposerStore((s) => s.attachmentsByThread[threadId]);
  const addAttachment = useComposerStore((s) => s.addAttachment);
  const removeAttachment = useComposerStore((s) => s.removeAttachment);
  const planMode = useComposerStore((s) => s.planMode);
  const setPlanMode = useComposerStore((s) => s.setPlanMode);
  return (
    <>
      <LastMessage threadId={threadId} />
      <SteerQueue
        items={steer.steerQueue}
        onEdit={steer.handleEditQueued}
        onSendNow={(item) => void steer.handleSendNowQueued(item)}
        onRemove={steer.handleRemoveQueued}
      />
      <ComposerCard
        threadId={threadId}
        draftKey={threadId}
        isStreaming={running}
        onSubmit={send.handleSend}
        onSteer={steer.handleSteer}
        onSide={(question) => actions.handleSide(question, threadId)}
        onClear={() => clearDraft(threadId)}
        target={{ id: "t1", name: "Mac", kind: "local", status: "online" } as ExecutionTarget}
        cwd="/repo"
        harness="claude-code"
        onHarnessChange={noop}
        modelKey="m"
        routeId="r"
        onSelectModel={noop}
        effort="high"
        onEffortChange={noop}
        fastMode={false}
        onFastModeChange={noop}
        planMode={planMode}
        onPlanModeChange={setPlanMode}
        attachments={attachments}
        onAddAttachment={(att) => addAttachment(att, threadId)}
        onRemoveAttachment={(id) => removeAttachment(id, threadId)}
      />
    </>
  );
}

/** The last message sent from the composer, editable like in the transcript. */
function LastMessage({ threadId }: { threadId: string }): React.JSX.Element | null {
  const stream = useThreadStreamStore((s) => s.threads[threadId]);
  const id = stream?.turnOrder.at(-1);
  const turn: TurnRecord | undefined = id ? stream?.turnsById[id] : undefined;
  if (!turn || turn.id === LIVE_TURN) return null;
  return (
    <TurnUserPrompt
      threadId={threadId}
      turn={turn}
      blocks={[]}
      userMessageText={turn.userMessage}
      outcomeCommand={false}
      readOnly={false}
      threadBusy={false}
      timestampLabel=""
      inboundMessage={null}
      chatSender={null}
      chatOrigin={undefined}
      chatMeta={{} as React.ComponentProps<typeof TurnUserPrompt>["chatMeta"]}
      onOpenDrivePath={noop}
    />
  );
}

interface View {
  /** `null`: the person left the thread, and its composer and hooks are gone. */
  threadId: string | null;
  running: boolean;
}

declare global {
  interface Window {
    pasteFixture: {
      show: (view: Partial<View>) => void;
      openPalette: () => void;
      /** Quotes an earlier message, as its Reply button does. */
      quote: () => void;
      /** Mentions the captain in the draft of `th-1`, as picking it in the @ menu does. */
      mention: () => void;
      signIn: (userId: string) => void;
      /** What the app does when the person signs out. */
      signOut: () => void;
    };
  }
}

function App(): React.JSX.Element {
  const [view, setView] = React.useState<View>({ threadId: "th-1", running: location.hash === "#running" });
  React.useEffect(() => {
    window.pasteFixture = {
      show: (next) => flushSync(() => setView((prev) => ({ ...prev, ...next }))),
      openPalette: () => openNewThreadPalette(),
      quote: () =>
        useComposerStore.getState().setReplyTo("th-1", {
          turnId: "turn-0", messageKey: "assistant", senderName: "ton618", preview: "Which log?",
        }),
      mention: () => {
        const store = useComposerStore.getState();
        store.addAttachment({ id: "captain:c1", kind: "captain", name: "ton618", token: "captain:ton618" }, "th-1");
        store.setDraft("th-1", "ask @\u2007ton618 about this");
      },
      signIn,
      signOut: () => resetClientStateForAuthChange({ queryClient }),
    };
  }, []);
  return (
    <>
      <div className="flex min-h-dvh flex-col justify-end gap-4 bg-panel p-3">
        {view.threadId && <ThreadView key={view.threadId} threadId={view.threadId} running={view.running} />}
      </div>
      <NewThreadPalette />
      <Toaster />
    </>
  );
}

createRoot(document.getElementById("root")!).render(
  <MemoryRouter>
    <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={navigation}>
        <TooltipProvider>
          <App />
        </TooltipProvider>
      </NavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
