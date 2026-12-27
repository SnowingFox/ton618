import * as React from "react";
import { useThread, type TurnRecord } from "@ton618/core";
import { Notice, NoticeAction } from "@ton618/ui";
import { FundingSheet } from "../billing/funding-sheet";
import { sandboxesPath } from "../cloud/cloud-model";
import { openModelPicker } from "../model-picker/model-picker";
import { useOptionalNavigation } from "../navigation";
import { ButtonSendContext } from "./button-send";
import { cloudProblem, type CloudFix } from "./cloud-problem";
import { useThreadReadOnly } from "./thread-read-only";

/** Turns whose fix was opened. Their next step is Retry, also after a trip to another page. */
const opened = new Set<string>();

/** What "Continue" sends after the longest run. Retry would start the message over and drop what the agent did. */
export const CONTINUE_MESSAGE = "Continue where you stopped.";

/** The one line of something in Cloud that stopped a turn, or never let it start. */
export function CloudTurnNotice({ turn, code, message, harnessLocked, onRetry, canContinue, retrying }: {
  turn: Pick<TurnRecord, "id" | "threadId" | "modelKey" | "planMode" | "sandboxRequestId" | "sandboxStatus">;
  code: string;
  message?: string;
  /** A side thread runs with its parent's harness. */
  harnessLocked?: boolean;
  /** Only when the turn can be sent again. */
  onRetry?: () => void;
  /** Nothing came after the turn, so a message goes on with it. */
  canContinue: boolean;
  retrying: boolean;
}): React.JSX.Element {
  // The setup kept on a turn doesn't know whose thread it is. The page already holds the thread.
  const thread = useThread(turn.threadId, { enabled: false }).data?.thread;
  const sideThread = Boolean(thread?.parentThreadId);
  const problem = cloudProblem({
    code,
    message,
    modelKey: turn.modelKey,
    requestId: turn.sandboxRequestId ?? turn.sandboxStatus?.requestId,
  });
  return (
    <Notice
      data-code={code}
      tone={problem.tone}
      hint={problem.hint}
      details={problem.details}
      live={canContinue}
      action={
        problem.fix === "continue" ? canContinue && <ContinueAction planMode={turn.planMode} />
        : problem.fix === "open_project" ? <OpenProjectAction projectId={thread?.projectId} /> : (
          <FixAction turnId={turn.id} fix={(harnessLocked || sideThread) && problem.fix === "switch_harness" ? "retry" : problem.fix} onRetry={onRetry} retrying={retrying} />
        )
      }
    >
      {problem.text}
    </Notice>
  );
}

/** Goes on where the agent was stopped, with a message of the viewer. */
function ContinueAction({ planMode }: { planMode?: boolean }): React.JSX.Element | null {
  const send = React.useContext(ButtonSendContext);
  const readOnly = useThreadReadOnly();
  return send && !readOnly ? <NoticeAction onClick={() => send(CONTINUE_MESSAGE, { planMode })}>Continue</NoticeAction> : null;
}

/** Sending the message again never helps: what helps is on the project's page. */
function OpenProjectAction({ projectId }: { projectId?: string }): React.JSX.Element | null {
  const nav = useOptionalNavigation();
  const readOnly = useThreadReadOnly();
  return nav && projectId && !readOnly ? <NoticeAction onClick={() => nav.push(`/projects/${projectId}`)}>Open project</NoticeAction> : null;
}

const LINKS: Partial<Record<CloudFix, { label: string; href: string }>> = {
  add_key: { label: "Add an API key", href: "/settings/models" },
  show_sandboxes: { label: "Show sandboxes", href: sandboxesPath() },
};

/** The one next step: the fix first, and Retry once it was opened. */
function FixAction({ turnId, fix, onRetry, retrying }: {
  turnId: string;
  fix: CloudFix;
  onRetry?: () => void;
  retrying: boolean;
}): React.JSX.Element | null {
  const nav = useOptionalNavigation();
  const readOnly = useThreadReadOnly();
  const [wasOpened, setWasOpened] = React.useState(() => opened.has(turnId));
  const [funding, setFunding] = React.useState(false);
  if (readOnly) return null;
  const done = () => {
    opened.add(turnId);
    setWasOpened(true);
  };
  const retry = onRetry ? (
    <NoticeAction onClick={onRetry} disabled={retrying}>{retrying ? "Retrying" : "Retry"}</NoticeAction>
  ) : null;
  if (fix === "retry" || (wasOpened && retry && !funding)) return retry;
  if (fix === "switch_harness") {
    return <NoticeAction onClick={() => { openModelPicker(); done(); }}>Switch harness</NoticeAction>;
  }
  if (fix === "add_credits") {
    return (
      <>
        <NoticeAction onClick={() => setFunding(true)}>Add credits</NoticeAction>
        <FundingSheet open={funding} onOpenChange={(open) => { setFunding(open); if (!open) done(); }} needs={["machine"]} />
      </>
    );
  }
  const link = LINKS[fix];
  return link && nav ? <NoticeAction onClick={() => { done(); nav.push(link.href); }}>{link.label}</NoticeAction> : retry;
}
