import * as React from "react";
import { ArrowUp, ChevronLeft, ChevronRight, CornerDownLeft, X } from "lucide-react";
import {
  useAnswerIssueAsk,
  useAutomations,
  useCaptainCrew,
  useFlows,
  useIssue,
  useIssues,
  useThemeStore,
  useWorkspaceStore,
  type Issue,
} from "@ton618/core";
import { Button, Kbd, Pressable, Skeleton, StreamingMarkdown, Textarea, cn, toast } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { ComposerCard, type ComposerCardProps } from "../composer/composer-card";
import { IssueEntityChip } from "../entities";
import { useNavigation } from "../navigation";
import { decisionPrimary } from "../outcomes/decision-primary";
import { useOutcomeDecisions } from "../workspace-panel/outcomes-tab";
import {
  askOption, canAnswerRequest, issueAnswerId, needsYouItems, optionIndexForKey,
  retainPendingDismissals, type NeedsYouItem,
} from "./needs-you-ask-model";
import { requestFocusTurn } from "./use-focus-turn";

export interface NeedsYouActions {
  onOpenIssue: (issue: Issue) => void;
  onOpenFlow: (code: string) => void;
  onOpenOutcomes?: () => void;
}

interface DockProps extends NeedsYouActions {
  captainId?: string;
  suspended: boolean;
  children: React.ReactNode;
}

/** Forward the full composer contract, including ordinary chat, steer and side drafts. */
export function NeedsYouComposer({
  captainId, suspended, onOpenIssue, onOpenFlow, ...composer
}: ComposerCardProps & Omit<DockProps, "children">) {
  return (
    <NeedsYouAskDock
      captainId={captainId}
      suspended={suspended}
      onOpenIssue={onOpenIssue}
      onOpenFlow={onOpenFlow}
      onOpenOutcomes={composer.onOpenOutcomes}
    >
      <ComposerCard {...composer} />
    </NeedsYouAskDock>
  );
}

export function NeedsYouAskDock(props: DockProps) {
  if (!props.captainId) return <>{props.children}</>;
  return <CaptainRequests key={props.captainId} {...props} captainId={props.captainId} />;
}

function CaptainRequests({
  captainId, suspended, children, ...actions
}: DockProps & { captainId: string }) {
  const issues = useIssues({ captainId, status: "needs_you", limit: 250 });
  const crew = useCaptainCrew(captainId, { refetchInterval: 5_000 });
  const automations = useAutomations({ captainId });
  const outcomes = useOutcomeDecisions(captainId);
  const flows = useFlows({ captainId, state: "active", limit: 60 });
  const [dismissed, setDismissed] = React.useState<Set<string>>(() => new Set());
  const pending = React.useMemo(() => needsYouItems({
    issues: issues.data, crew: crew.data, automations: automations.data, outcomes, flows: flows.data,
  }), [issues.data, crew.data, automations.data, outcomes, flows.data]);
  React.useEffect(() => {
    setDismissed((prev) => retainPendingDismissals(prev, pending));
  }, [pending]);
  const items = pending.filter((item) => !dismissed.has(item.key));
  const [openKey, setOpenKey] = React.useState<string>();
  const index = items.findIndex((item) => item.key === openKey);
  const active = suspended ? undefined : items[index];
  const issue = active?.kind === "issue" ? active.issue : undefined;
  const detail = useIssue(issue?.id);
  const answer = useAnswerIssueAsk();
  const busy = answer.isPending;
  const sending = React.useRef(false);
  const [drafts, setDrafts] = React.useState<Record<string, string>>({});
  const pill = React.useRef<HTMLButtonElement>(null);
  const canAnswer = canAnswerRequest(active, detail.data);
  const custom = active?.kind === "issue" && (canAnswer || detail.isLoading) && active.ask?.allowOther !== false;

  function close() {
    setOpenKey(undefined);
    requestAnimationFrame(() => pill.current?.focus({ preventScroll: true }));
  }

  function dismiss(key: string) {
    setDismissed((prev) => new Set(prev).add(key));
    close();
  }

  async function submit(text: string) {
    if (active?.kind !== "issue" || !canAnswer || sending.current || !text.trim()) return;
    const revision = useWorkspaceStore.getState().scopeRevision;
    sending.current = true;
    try {
      const askId = issueAnswerId(active.issue);
      if (!askId) return;
      await answer.mutateAsync({
        idOrCode: active.issue.id,
        input: { askId, answer: text.trim() },
      });
      if (useWorkspaceStore.getState().scopeRevision !== revision) return;
      setDrafts((prev) => ({ ...prev, [active.key]: "" }));
      dismiss(active.key);
    } catch (error) {
      if (useWorkspaceStore.getState().scopeRevision !== revision) return;
      toast.error(error instanceof Error ? error.message : "Couldn't send answer");
    } finally {
      sending.current = false;
    }
  }

  return (
    <>
      {active ? (
        <NeedsYouCard
          key={active.key}
          item={active}
          index={index}
          count={items.length}
          busy={busy}
          loading={Boolean(issue && detail.isLoading)}
          canAnswer={canAnswer}
          custom={custom}
          draft={drafts[active.key] ?? ""}
          onDraft={(text) => setDrafts((prev) => ({ ...prev, [active.key]: text }))}
          onClose={close}
          onDismiss={() => active.collapseOnly ? close() : dismiss(active.key)}
          onSwitch={(delta) => setOpenKey(items[(index + delta + items.length) % items.length]?.key)}
          onSubmit={submit}
          {...actions}
        />
      ) : !suspended && items[0] ? (
        <NeedsYouPill ref={pill} count={items.length} title={items[0].title} onOpen={() => setOpenKey(items[0]!.key)} />
      ) : null}
      {/* Keep the chat draft, uploads and toolbar state mounted. Answers are plain text,
          never slash commands, chat steers or attachments from the underlying draft. */}
      <div className={custom ? "hidden" : "contents"} inert={custom || undefined}>{children}</div>
    </>
  );
}

export function NeedsYouPill({ count, title, onOpen, ref }: {
  count: number;
  title: string;
  onOpen: () => void;
  ref?: React.Ref<HTMLButtonElement>;
}) {
  return (
    <Pressable
      ref={ref}
      data-slot="needs-you-pill"
      type="button"
      aria-label={`Needs you, ${count} pending. ${title}`}
      aria-expanded={false}
      onClick={onOpen}
      className="inline-flex min-h-8 max-w-full items-center gap-2 self-center rounded-full border-[0.5px] border-primary/45 bg-card px-3 py-1.5 text-[12.5px] font-medium text-primary-ink shadow-plate transition-colors hover:border-primary hover:bg-secondary"
    >
      <span className="min-w-4.5 shrink-0 rounded-full bg-primary px-1 text-center text-[11px] leading-4.5 text-primary-foreground tabular-nums">{count}</span>
      <span className="truncate">{title}</span>
    </Pressable>
  );
}

interface CardProps extends NeedsYouActions {
  item: NeedsYouItem;
  index: number;
  count: number;
  busy: boolean;
  loading: boolean;
  canAnswer: boolean;
  custom: boolean;
  draft: string;
  onDraft: (text: string) => void;
  onClose: () => void;
  onDismiss: () => void;
  onSwitch: (delta: number) => void;
  onSubmit: (answer: string) => void;
}

export function NeedsYouCard({
  item, index, count, busy, loading, canAnswer, custom, draft, onDraft,
  onClose, onDismiss, onSwitch, onSubmit, onOpenIssue, ...actions
}: CardProps) {
  const card = React.useRef<HTMLElement>(null);
  const choices = item.kind === "issue" ? (item.ask?.options ?? []).map(askOption) : [];
  const [selected, setSelected] = React.useState(() => Math.max(0, choices.findIndex((o) => o.recommended)));
  const [typing, setTyping] = React.useState(Boolean(draft));
  const useDraft = custom && typing && Boolean(draft.trim());
  const answer = useDraft ? draft.trim() : choices[selected]?.answer ?? "";
  const issue = "issue" in item ? item.issue : undefined;
  const enterToSend = useThemeStore((s) => s.enterToSend);
  const titleId = React.useId();
  React.useLayoutEffect(() => { card.current?.focus({ preventScroll: true }); }, []);

  function pick(i: number) {
    setTyping(false);
    setSelected(i);
    card.current?.querySelector<HTMLElement>(`[data-option="${i}"]`)?.focus();
  }

  function keyDown(event: React.KeyboardEvent<HTMLElement>) {
    if (event.nativeEvent.isComposing || event.altKey || event.metaKey || event.ctrlKey || event.shiftKey || busy) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      onClose();
      return;
    }
    if (!canAnswer) return;
    const option = (event.target as HTMLElement).dataset.option;
    const next = optionIndexForKey(event.key, option === undefined ? selected : Number(option), choices.length);
    if (next !== null) {
      event.preventDefault();
      pick(next);
    } else if (event.key === "Enter" && !event.repeat &&
      (event.target === event.currentTarget || option !== undefined)) {
      event.preventDefault();
      const value = option === undefined ? answer : choices[Number(option)]?.answer;
      if (value) onSubmit(value);
    }
  }

  return (
    <>
      <section
        ref={card}
        data-slot="needs-you-card"
        aria-labelledby={titleId}
        tabIndex={-1}
        onKeyDown={keyDown}
        className="flex max-h-[min(55dvh,32rem)] min-w-0 flex-col gap-3 rounded-xl border-[0.5px] border-border-2 bg-card p-4 shadow-plate outline-none max-sm:gap-2 max-sm:p-3"
      >
        <div className="flex shrink-0 items-center gap-1 text-caption text-muted-foreground-2">
          <span className="mr-auto font-medium">Needs you</span>
          {count > 1 && (
            <>
              <Button variant="ghost" size="icon-xs" aria-label="Previous request" disabled={busy} onClick={() => onSwitch(-1)}><ChevronLeft /></Button>
              <span className="tabular-nums">{index + 1} / {count}</span>
              <Button variant="ghost" size="icon-xs" aria-label="Next request" disabled={busy} onClick={() => onSwitch(1)}><ChevronRight /></Button>
            </>
          )}
          <Button variant="ghost" size="icon-xs" aria-label="Collapse request" disabled={busy} onClick={onClose}><X /></Button>
        </div>
        <div className="min-h-0 space-y-3 overflow-y-auto overscroll-contain wrap-anywhere">
          <div>
            <h3 id={titleId} className="text-[15px] leading-snug font-semibold tracking-[-0.01em]">{item.title}</h3>
            <div className="mt-0.5 flex items-center gap-1.5 text-caption text-muted-foreground-2">
              {item.createdAt && <time dateTime={item.createdAt}>{formatRelativeTimeAgo(item.createdAt)}</time>}
              {issue && <IssueEntityChip issue={issue} onSelectIssue={onOpenIssue} />}
            </div>
          </div>
          {item.body && <StreamingMarkdown content={item.body} mode="full" isStreaming={false} className="text-[12.5px] leading-[1.55]" />}
          {choices.length > 0 && (
            <div className="flex flex-col gap-0.5">
              {choices.map((choice, i) => {
                const current = canAnswer && !useDraft && selected === i;
                return (
                  <Pressable
                    key={i}
                    type="button"
                    aria-pressed={current}
                    data-option={i}
                    disabled={!canAnswer || busy}
                    onClick={() => pick(i)}
                    className={cn(
                      "flex w-full items-start gap-2.5 rounded-md px-2 py-1.5 text-left text-[12.5px] leading-5 outline-offset-[-2px] hover:bg-secondary/65 focus-visible:ring-inset",
                      current ? "bg-secondary/70 font-medium" : "text-muted-foreground-1",
                    )}
                  >
                    <Kbd className="mt-px size-4.5 shrink-0 bg-foreground/[0.055] font-sans text-caption">{i + 1}</Kbd>
                    <span className="min-w-0">
                      {choice.label}
                      {choice.recommended && <span className="ml-2 text-caption font-normal text-muted-foreground-2">Recommended</span>}
                      {choice.description && <span className="block text-caption font-normal text-muted-foreground-2">{choice.description}</span>}
                    </span>
                  </Pressable>
                );
              })}
            </div>
          )}
        </div>
        <div className="flex shrink-0 items-center justify-between gap-2">
          <Button variant="outline" size="sm" disabled={busy} onClick={onDismiss}>
            {item.collapseOnly ? "Collapse" : "Hide for now"}
          </Button>
          {loading ? <Skeleton className="h-7 w-28" /> : canAnswer ? (
            <Button {...decisionPrimary} size="sm" disabled={busy || !answer} onClick={() => onSubmit(answer)}>
              {busy ? "Sending…" : "Send answer"} <CornerDownLeft className="size-3.5 opacity-75" />
            </Button>
          ) : (
            <ReviewRequest item={item} onOpenIssue={onOpenIssue} onClose={onClose} {...actions} />
          )}
        </div>
      </section>
      {custom && (
        <div data-slot="answer-composer" className="flex items-end gap-2 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-[var(--composer-surface,var(--card))] p-2 shadow-composer focus-within:border-(--focus-border) focus-within:shadow-(--sh-composer-focus)">
          <Textarea
            aria-label="Custom answer"
            rows={1}
            placeholder="Or type your own answer"
            value={draft}
            disabled={busy || loading}
            onChange={(e) => { setTyping(true); onDraft(e.target.value); }}
            onFocus={() => setTyping(true)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.keyCode === 229) return;
              if (e.key === "Escape") {
                e.stopPropagation();
                onClose();
              } else if (e.key === "Enter" && !e.shiftKey && !e.altKey && (enterToSend || e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                if (!e.repeat && draft.trim()) onSubmit(draft);
              }
            }}
            className="max-h-[min(18dvh,10rem)] min-h-8 resize-none border-0 bg-transparent px-1.5 py-1.5 text-[12.5px] leading-5 shadow-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0"
          />
          <Button variant="soft" size="icon" shape="pill" className="p-0 md:px-0" aria-label="Send custom answer" disabled={busy || loading || !draft.trim()} onClick={() => onSubmit(draft)}><ArrowUp /></Button>
        </div>
      )}
    </>
  );
}

function ReviewRequest({ item, onOpenIssue, onOpenFlow, onOpenOutcomes, onClose }: NeedsYouActions & {
  item: NeedsYouItem;
  onClose: () => void;
}) {
  const nav = useNavigation();
  function review() {
    onClose();
    switch (item.kind) {
      case "thread": return nav.push(`/threads/${item.threadId}`);
      case "issue": return onOpenIssue(item.issue);
      case "flow": return onOpenFlow(item.code);
      case "automation": return nav.push(`/automations/${item.id}`);
      case "outcome":
        if (item.decision.card) requestFocusTurn(item.decision.card);
        return onOpenOutcomes?.();
    }
  }
  return <Button variant="outline" size="sm" onClick={review}>Review {item.kind}<ChevronRight /></Button>;
}
