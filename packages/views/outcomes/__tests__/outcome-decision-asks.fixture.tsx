/**
 * The outcome page's decision cards (TON-341 review) beside a thread dock question, for the
 * real-browser keyboard, IME and 409 test. Two outcomes render through the real detail view's
 * cards and action handler; the dock tray is the thread's own `QuestionTray`. HTTP is mocked by
 * the test.
 */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, queryKeys, useOutcome, type QuestionBlock } from "@ton618/core";
import { Button } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { QuestionTray } from "../../thread/question-tray";
import { IssueAskCard } from "../../workspace-panel/issue-detail/issue-ask-card";
import { useOutcomeActionHandler } from "../outcome-actions";
import { OutcomeDecisionCards } from "../outcome-decision-asks";

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false, staleTime: 0 } });
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const navigation = {
  pathname: "/captains/outcomes",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

function OutcomeDecisions({ code }: { code: string }): React.JSX.Element | null {
  const detail = useOutcome(code);
  const outcome = detail.data?.outcome;
  const { onAction, pending, dialogs } = useOutcomeActionHandler(outcome);
  if (!outcome) return null;
  return (
    <section data-outcome={code}>
      <OutcomeDecisionCards outcome={outcome} onAction={onAction} pending={pending} />
      {dialogs}
    </section>
  );
}

const DOCK_QUESTION: QuestionBlock = {
  id: "q-block",
  turnId: "turn-1",
  seq: 1,
  kind: "question",
  questionId: "dock-q",
  status: "pending",
  questions: [
    {
      id: "q1",
      header: "Storage",
      prompt: "Which storage backend?",
      options: [{ label: "Cloudflare R2" }, { label: "Local disk" }],
      allowOther: false,
    },
  ],
};

function Fixture(): React.JSX.Element {
  const [dock, setDock] = React.useState(location.hash.includes("dock"));
  return (
    <main>
      <Button variant="ghost" size="sm">
        Before
      </Button>
      <OutcomeDecisions code="OC-1" />
      <OutcomeDecisions code="OC-2" />
      <Button variant="ghost" size="sm">
        After
      </Button>
      <Button variant="ghost" size="sm" onClick={() => void queryClient.invalidateQueries({ queryKey: queryKeys.outcomes.all })}>
        Refresh
      </Button>
      <Button variant="ghost" size="sm" onClick={() => setDock((v) => !v)}>
        Toggle dock
      </Button>
      {location.hash.includes("issue") && (
        <section data-outcome="issue">
          <IssueAskCard
            issue={{ id: "iss-1", code: "TON-1", number: 1, title: "Storage", status: "needs_you", priority: "high", needsYou: true, createdAt: "2026-12-21T10:00:00Z", updatedAt: "2026-12-21T10:00:00Z" }}
            ask={{ id: "ask-1", issueId: "iss-1", question: "Which bucket?", options: [{ label: "R2" }, { label: "Local" }], allowOther: false, status: "pending", askedByKind: "bot", askedByName: "ton618", createdAt: "2026-12-21T10:00:00Z" }}
          />
        </section>
      )}
      {dock && (
        <div data-slot="fixture-dock">
          <QuestionTray threadId="th-1" block={DOCK_QUESTION} />
        </div>
      )}
    </main>
  );
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <Fixture />
    </NavigationProvider>
  </CoreProvider>,
);
