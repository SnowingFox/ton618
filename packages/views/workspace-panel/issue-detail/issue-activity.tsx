import * as React from "react";
import { ChevronDown, ChevronsDownUp, ChevronsUpDown } from "lucide-react";
import {
  useCaptains,
  useIssueEvents,
  usePlatform,
  type FleetThreadStatus,
  type IssueDetail,
  type IssueEventsFilter,
  type IssueLink,
  type Thread,
} from "@ton618/core";
import { Button, DotGridLoader, Markdown, Skeleton, TextShimmer, cn } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import { ThreadEntityChip } from "../../entities";
import {
  describeIssueEvent,
  describeIssueEventParts,
  findUnreadActivityIndex,
  groupActivity,
  issueNeedsYou,
  readIssueActivitySeen,
  writeIssueActivitySeen,
  type ActivityActor,
  type ActivityEntry,
  type IssueEventPart,
  type IssueEventThreadRef,
} from "../issue-model";
import {
  ActorAvatar,
  CollapsibleGroup,
  type BotIdentity,
} from "../issue-primitives";

const FILTERS: { id: IssueEventsFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "comments", label: "Comments" },
  { id: "agents", label: "Agents & captains" },
];

export interface ActorResolver {
  bot: BotIdentity | null;
  botsById?: ReadonlyMap<string, BotIdentity>;
  crewById: ReadonlyMap<string, Thread>;
  links?: readonly IssueLink[];
}

function makeFallbackThread(ref: {
  id: string;
  code?: string;
  title?: string;
}): FleetThreadStatus {
  return {
    threadId: ref.id,
    code: ref.code,
    title: ref.title || ref.code || "Crew thread",
    status: "idle",
    harness: "claude-code",
    activeTasksCount: 0,
    needsAttention: false,
    lastActivityAt: "",
    totalCostUsd: 0,
  };
}

/** The id of a thread actor (a crew thread or a fleet row). */
function actorThreadId(thread: Thread | FleetThreadStatus): string {
  return "threadId" in thread ? thread.threadId : thread.id;
}

function resolveThreadChipTarget(
  ref: IssueEventThreadRef | undefined,
  r: ActorResolver,
): Thread | FleetThreadStatus | null {
  if (!ref) return null;
  if (ref.id) {
    const exact = r.crewById.get(ref.id);
    if (exact) return exact;
    const link = r.links?.find((l) => l.kind === "thread" && l.threadId === ref.id);
    return makeFallbackThread({
      id: ref.id,
      code: ref.code ?? link?.threadCode,
      title: ref.title ?? link?.threadTitle,
    });
  }
  if (ref.code) {
    const upper = ref.code.toUpperCase();
    for (const t of r.crewById.values()) {
      if (t.code?.toUpperCase() === upper) return t;
    }
    const link = r.links?.find(
      (l) => l.kind === "thread" && l.threadId && l.threadCode?.toUpperCase() === upper,
    );
    if (link?.threadId) {
      return makeFallbackThread({
        id: link.threadId,
        code: link.threadCode ?? ref.code,
        title: link.threadTitle ?? ref.title,
      });
    }
  }
  return null;
}

function resolveActor(actor: ActivityActor, r: ActorResolver) {
  if (actor.kind === "bot") {
    const bot =
      (actor.id && r.botsById?.get(actor.id)) ||
      (r.bot && (!actor.id || actor.id === r.bot.id) ? r.bot : null);
    return {
      name: actor.name || bot?.name || "Captain",
      bot,
      threadCode: undefined,
      thread: null as Thread | FleetThreadStatus | null,
    };
  }
  if (actor.kind === "thread") {
    const t = actor.id ? r.crewById.get(actor.id) : undefined;
    const link = actor.id
      ? r.links?.find((l) => l.kind === "thread" && l.threadId === actor.id)
      : undefined;
    const code = t?.code ?? link?.threadCode;
    const name = actor.name || t?.title || link?.threadTitle || code || "Crew thread";
    const thread: Thread | FleetThreadStatus | null =
      t ?? (actor.id ? makeFallbackThread({ id: actor.id, code, title: name }) : null);
    return {
      name,
      bot: null,
      threadCode: code,
      thread,
    };
  }
  if (actor.kind === "user") {
    return { name: actor.name || "You", bot: null, threadCode: undefined, thread: null };
  }
  return { name: actor.name || "Ton618", bot: null, threadCode: undefined, thread: null };
}

/** Actor name: neutral thread reference when the actor is a thread, medium text otherwise. */
function ActorName({
  who,
  className,
}: {
  who: ReturnType<typeof resolveActor>;
  className?: string;
}): React.JSX.Element {
  if (who.thread) {
    return (
      <ThreadEntityChip
        thread={who.thread}
        variant="reference"
        hideIcon
        className={cn(
          "mx-0 min-w-0 shrink px-0 py-0 font-medium",
          className,
        )}
      />
    );
  }
  return (
    <span title={who.name} className={cn("min-w-0 shrink truncate font-medium text-foreground/90", className)}>
      {who.name}
    </span>
  );
}

function EventDescription({
  parts,
  resolver,
  className,
}: {
  parts: readonly IssueEventPart[];
  resolver: ActorResolver;
  className?: string;
}): React.JSX.Element {
  const hasThreadChip = parts.some((p) => Boolean(p.threadRef && resolveThreadChipTarget(p.threadRef, resolver)));
  if (hasThreadChip) {
    return (
      <span className={cn("inline-flex min-w-0 items-center gap-0.5 overflow-hidden text-muted-foreground-2", className)}>
        {parts.map((part, idx) => {
          const threadTarget = part.threadRef
            ? resolveThreadChipTarget(part.threadRef, resolver)
            : null;
          if (threadTarget) {
            return (
              <ThreadEntityChip
                key={idx}
                thread={threadTarget}
                variant="reference"
                className="mx-0 min-w-0 shrink px-1 py-0 font-normal"
              />
            );
          }
          return part.emphasis ? (
            <span key={idx} className="min-w-0 shrink truncate font-normal text-foreground/80">
              {part.text}
            </span>
          ) : (
            <span key={idx} className="shrink-0 whitespace-pre">
              {part.text}
            </span>
          );
        })}
      </span>
    );
  }

  return (
    <span className={cn("min-w-0 truncate text-muted-foreground-2", className)}>
      {parts.map((part, idx) =>
        part.emphasis ? (
          <span key={idx} className="font-normal text-foreground/80">
            {part.text}
          </span>
        ) : (
          <React.Fragment key={idx}>{part.text}</React.Fragment>
        ),
      )}
    </span>
  );
}

export function NewActivityDivider(): React.JSX.Element {
  return (
    <li
      role="separator"
      aria-label="New activity"
      data-slot="activity-new-divider"
      className="flex items-center gap-2.5 py-1.5"
    >
      <span className="h-[0.5px] flex-1 bg-[var(--text-link)]/35" aria-hidden="true" />
      <span className="shrink-0 text-micro font-medium text-[var(--text-link)]">New</span>
      <span className="h-[0.5px] flex-1 bg-[var(--text-link)]/35" aria-hidden="true" />
    </li>
  );
}

export function EventsRow({
  entry,
  resolver,
  defaultOpen = false,
}: {
  entry: Extract<ActivityEntry, { kind: "events" }>;
  resolver: ActorResolver;
  defaultOpen?: boolean;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultOpen);
  const panelId = React.useId();
  const who = resolveActor(entry.actor, resolver);
  const single = entry.events.length === 1;
  const relativeTime = formatRelativeTimeAgo(entry.createdAt);
  const absoluteTime = entry.createdAt ? new Date(entry.createdAt).toLocaleString() : undefined;

  if (single) {
    const ev = entry.events[0]!;
    const parts = describeIssueEventParts(ev);
    const fullText = `${who.name} ${describeIssueEvent(ev)}`;
    return (
      <li data-slot="activity-event-row" className="flex flex-col">
        <div className="flex h-6 min-w-0 items-center pr-1 pl-4 text-caption leading-4 text-muted-foreground-2">
          <ActorAvatar
            kind={entry.actor.kind}
            name={who.name}
            bot={who.bot}
            threadCode={who.threadCode}
            threadId={who.thread ? actorThreadId(who.thread) : undefined}
            threadStatus={who.thread?.status}
            size={16}
          />
          <div
            title={fullText}
            className="ml-1.5 flex min-w-0 flex-1 items-center gap-1 overflow-hidden whitespace-nowrap"
          >
            <span className="flex min-w-0 items-center gap-1 overflow-hidden">
              <ActorName who={who} className="max-w-[38%]" />
              <EventDescription parts={parts} resolver={resolver} className="shrink" />
            </span>
            <span className="shrink-0 text-muted-foreground-3" aria-hidden="true">
              ·
            </span>
            <span
              title={absoluteTime}
              className="shrink-0 text-muted-foreground-3 tabular-nums"
            >
              {relativeTime}
            </span>
          </div>
        </div>
      </li>
    );
  }

  const groupLabel = `made ${entry.events.length} updates`;
  const toggle = () => setOpen((v) => !v);
  return (
    <li data-slot="activity-event-group" className="flex flex-col">
      <div className="group/ev flex h-6 w-full min-w-0 items-center rounded-md pr-1 pl-0 text-caption leading-4 text-muted-foreground-2 transition-colors hover:bg-secondary/50">
        <Button variant="ghost"
          type="button"
          aria-expanded={open}
          aria-controls={panelId}
          aria-label={open ? `Collapse ${who.name} updates` : `Expand ${who.name} updates`}
          onClick={toggle}
          className="inline-flex h-6 w-4 shrink-0 cursor-pointer items-center justify-start rounded-sm pl-0.5 text-muted-foreground-3 outline-none transition-colors group-hover/ev:text-muted-foreground-1 focus-visible:ring-2 focus-visible:ring-ring/25"
        >
          <span aria-hidden="true" data-slot="activity-expand-chevron" className="inline-flex items-center">
            {open ? (
              <ChevronsDownUp className="size-[11px]" />
            ) : (
              <ChevronsUpDown className="size-[11px]" />
            )}
          </span>
        </Button>
        <ActorAvatar
          kind={entry.actor.kind}
          name={who.name}
          bot={who.bot}
          threadCode={who.threadCode}
          threadId={who.thread ? actorThreadId(who.thread) : undefined}
          threadStatus={who.thread?.status}
          size={16}
        />
        <div
          title={`${who.name} ${groupLabel}`}
          className="ml-1.5 flex min-w-0 flex-1 items-center gap-1 overflow-hidden whitespace-nowrap"
        >
          <ActorName who={who} />
          <Button variant="ghost"
            type="button"
            aria-expanded={open}
            aria-controls={panelId}
            onClick={toggle}
            className="inline-flex shrink-0 cursor-pointer items-baseline gap-1 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/25"
          >
            <span className="text-muted-foreground-2">{groupLabel}</span>
            <span className="text-muted-foreground-3" aria-hidden="true">
              ·
            </span>
            <span
              title={absoluteTime}
              className="text-muted-foreground-3 tabular-nums"
            >
              {relativeTime}
            </span>
          </Button>
        </div>
      </div>
      <CollapsibleGroup open={open}>
        <ul
          id={panelId}
          data-slot="activity-event-group-list"
          className="mt-0.5 mb-1 ml-[23.5px] flex flex-col gap-1 border-l border-border-2 py-0.5 pr-1 pl-[13.5px]"
        >
          {entry.events.map((ev) => {
            const evParts = describeIssueEventParts(ev);
            const evText = describeIssueEvent(ev);
            return (
              <li
                key={ev.id}
                title={evText}
                className="flex min-w-0 items-center gap-1 overflow-hidden whitespace-nowrap text-caption leading-4 text-muted-foreground-2"
              >
                <EventDescription parts={evParts} resolver={resolver} />
                <span className="shrink-0 text-muted-foreground-3" aria-hidden="true">
                  ·
                </span>
                <span
                  title={ev.createdAt ? new Date(ev.createdAt).toLocaleString() : undefined}
                  className="shrink-0 text-muted-foreground-3 tabular-nums"
                >
                  {formatRelativeTimeAgo(ev.createdAt)}
                </span>
              </li>
            );
          })}
        </ul>
      </CollapsibleGroup>
    </li>
  );
}

export function CommentCard({
  entry,
  resolver,
}: {
  entry: Extract<ActivityEntry, { kind: "comment" }>;
  resolver: ActorResolver;
}): React.JSX.Element {
  const platform = usePlatform();
  const who = resolveActor(entry.actor, resolver);
  return (
    <li data-slot="activity-comment-card" className="my-0.5">
      <div className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card px-4 py-2">
        <div className="flex min-w-0 items-center gap-1.5 text-caption leading-4">
          <ActorAvatar
            kind={entry.actor.kind}
            name={who.name}
            bot={who.bot}
            threadCode={who.threadCode}
            threadId={who.thread ? actorThreadId(who.thread) : undefined}
            threadStatus={who.thread?.status}
            size={16}
          />
          {who.thread ? (
            <ThreadEntityChip
              thread={who.thread}
              variant="reference"
              hideIcon
              className="mx-0 min-w-0 shrink px-0 py-0 font-medium"
            />
          ) : (
            <span title={who.name} className="min-w-0 truncate font-medium text-foreground">
              {who.name}
            </span>
          )}
          <span
            title={entry.createdAt ? new Date(entry.createdAt).toLocaleString() : undefined}
            className="shrink-0 whitespace-nowrap text-muted-foreground-3 tabular-nums"
          >
            {formatRelativeTimeAgo(entry.createdAt)}
          </span>
        </div>
        <div className="text-foreground/90">
          <Markdown
            className="text-caption leading-[1.55] [&_li]:leading-[1.55] [&_ol]:my-1.5 [&_p]:my-1.5 [&_ul]:my-1.5"
            onUrlClick={(url) => void platform.openExternal(url)}
          >
            {entry.body}
          </Markdown>
        </div>
      </div>
    </li>
  );
}

export interface RespondingActor {
  kind: "captain" | "crew";
  name: string;
  bot?: BotIdentity;
  threadCode?: string;
  thread?: Thread;
}

export function IssueActivity({
  issueId,
  detail,
  bot,
  botsById,
  crew,
  captainRunning,
  lastReadAt,
}: {
  issueId: string;
  detail: IssueDetail;
  bot: BotIdentity | null;
  botsById?: ReadonlyMap<string, BotIdentity>;
  crew: readonly Thread[];
  /** Explicit override when the caller already knows the owning Captain is running. */
  captainRunning?: boolean;
  /** Optional override for the unread "New" divider boundary (defaults to browser seen state). */
  lastReadAt?: string | null;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(true);
  const [filter, setFilter] = React.useState<IssueEventsFilter>("all");
  const [seenBaseline, setSeenBaseline] = React.useState<string | null>(() =>
    readIssueActivitySeen(issueId),
  );
  const prevIssueIdRef = React.useRef<string>(issueId);
  const mountedAtRef = React.useRef<number>(Date.now());

  React.useEffect(() => {
    if (prevIssueIdRef.current !== issueId) {
      prevIssueIdRef.current = issueId;
      setSeenBaseline(readIssueActivitySeen(issueId));
      mountedAtRef.current = Date.now();
    }
  }, [issueId]);

  // The events endpoint may not exist yet on older servers: never retry, fall back to the detail.
  const eventsQuery = useIssueEvents(issueId, "all", { retry: false, staleTime: 5_000 });
  const captainsQuery = useCaptains();

  const events =
    eventsQuery.data && eventsQuery.data.length > 0 ? eventsQuery.data : (detail.events ?? []);
  const entries = React.useMemo(
    () =>
      groupActivity({
        events,
        comments: detail.comments,
        issue: detail.issue,
        filter,
      }),
    [events, detail.comments, detail.issue, filter],
  );

  // Latest timestamp across all activity (independent of the active filter tab).
  const latestActivityIso = React.useMemo(() => {
    let best = detail.issue.updatedAt || detail.issue.createdAt || "";
    let bestMs = Date.parse(best) || 0;
    for (const ev of events) {
      const ms = Date.parse(ev.createdAt) || 0;
      if (ms > bestMs) {
        bestMs = ms;
        best = ev.createdAt;
      }
    }
    for (const c of detail.comments) {
      const ms = Date.parse(c.createdAt) || 0;
      if (ms > bestMs) {
        bestMs = ms;
        best = c.createdAt;
      }
    }
    return best;
  }, [detail.issue.updatedAt, detail.issue.createdAt, events, detail.comments]);

  const loading = eventsQuery.isLoading && !detail.events?.length;

  // Clear the "New" divider immediately if the owner posts a comment during this visit.
  React.useEffect(() => {
    if (lastReadAt !== undefined) return;
    let newestUserMs = 0;
    let newestUserIso = "";
    for (const c of detail.comments) {
      if ((c.authorKind || "user") !== "user") continue;
      const ms = Date.parse(c.createdAt) || 0;
      if (ms > mountedAtRef.current && ms > newestUserMs) {
        newestUserMs = ms;
        newestUserIso = c.createdAt;
      }
    }
    if (newestUserIso) {
      setSeenBaseline(newestUserIso);
      writeIssueActivitySeen(issueId, newestUserIso);
    }
  }, [detail.comments, issueId, lastReadAt]);

  // Persist seen watermark to storage once the user has actually viewed the activity
  // (guarding against StrictMode's instant 0ms mount→cleanup cycle erasing the first-visit divider).
  React.useEffect(() => {
    if (loading || !latestActivityIso) return;
    const markSeen = () => writeIssueActivitySeen(issueId, latestActivityIso);
    const timer = window.setTimeout(markSeen, 1_500);
    return () => {
      window.clearTimeout(timer);
      if (Date.now() - mountedAtRef.current >= 300) markSeen();
    };
  }, [issueId, latestActivityIso, loading]);

  const unreadIndex = React.useMemo(
    () =>
      findUnreadActivityIndex(entries, {
        lastReadAt: lastReadAt !== undefined ? lastReadAt : seenBaseline,
        needsYou: issueNeedsYou(detail.issue),
      }),
    [entries, lastReadAt, seenBaseline, detail.issue],
  );

  const resolver: ActorResolver = React.useMemo(
    () => ({
      bot,
      botsById,
      crewById: new Map(crew.map((t) => [t.id, t])),
      links: detail.links,
    }),
    [bot, botsById, crew, detail.links],
  );

  // Detect live responding Captain or assigned crew thread.
  const respondingActor: RespondingActor | null = React.useMemo(() => {
    const issue = detail.issue;
    if (issue.assignedThreadId) {
      const assignedCrew = crew.find((t) => t.id === issue.assignedThreadId);
      if (assignedCrew && assignedCrew.status === "running") {
        return {
          kind: "crew",
          name: assignedCrew.title || assignedCrew.code || "Crew thread",
          threadCode: assignedCrew.code,
          thread: assignedCrew,
        };
      }
    }
    const ownerId = issue.captainId ?? bot?.id;
    const ownerThread = ownerId
      ? (captainsQuery.data ?? []).find((c) => c.id === ownerId)
      : undefined;
    if (captainRunning || ownerThread?.status === "running") {
      const resolvedBot: BotIdentity = bot ?? {
        id: ownerThread?.id ?? ownerId ?? "captain",
        name: ownerThread?.title || "Captain",
        avatar: ownerThread?.captainAvatar,
      };
      return {
        kind: "captain",
        name: resolvedBot.name,
        bot: resolvedBot,
      };
    }
    return null;
  }, [detail.issue, crew, captainsQuery.data, captainRunning, bot]);

  return (
    <section data-slot="issue-activity" className="flex flex-col gap-2">
      <div
        data-slot="issue-activity-header"
        className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5"
      >
        <Button variant="ghost"
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
          className="group/act inline-flex h-6 cursor-pointer items-center gap-1 rounded-sm text-caption font-medium text-muted-foreground-2 outline-none transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
        >
          <span>Activity</span>
          <ChevronDown
            aria-hidden="true"
            className={cn(
              "size-3 text-muted-foreground-3 transition-transform duration-150 group-hover/act:text-muted-foreground-1",
              !open && "-rotate-90",
            )}
          />
        </Button>

        <div
          role="tablist"
          aria-label="Activity filter"
          data-slot="issue-activity-filters"
          className="inline-flex items-center gap-0.5"
        >
          {FILTERS.map((f) => {
            const active = filter === f.id;
            return (
              <Button variant="ghost"
                key={f.id}
                type="button"
                role="tab"
                aria-selected={active}
                onClick={() => setFilter(f.id)}
                className={cn(
                  "inline-flex h-6 cursor-pointer items-center rounded-md px-2 text-caption font-medium whitespace-nowrap outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/25",
                  active
                    ? "bg-secondary text-foreground"
                    : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                )}
              >
                {f.label}
              </Button>
            );
          })}
        </div>
      </div>

      <CollapsibleGroup open={open}>
        {loading ? (
          <div className="flex flex-col gap-1.5 py-0.5" aria-hidden="true">
            {[42, 56, 36].map((w, i) => (
              <div key={i} className="flex h-6 items-center gap-1.5 pl-4">
                <Skeleton className="size-4 shrink-0 rounded-[4px]" />
                <Skeleton className="h-3 rounded-[3px]" style={{ width: `${w}%` }} />
              </div>
            ))}
          </div>
        ) : entries.length === 0 && !respondingActor ? (
          <p className="py-1 pl-4 text-caption text-muted-foreground-3">
            {filter === "comments" ? "No comments yet." : "No activity yet."}
          </p>
        ) : (
          <ol className="flex flex-col gap-1.5">
            {entries.map((entry, idx) => (
              <React.Fragment key={entry.id}>
                {unreadIndex === idx && <NewActivityDivider />}
                {entry.kind === "comment" ? (
                  <CommentCard entry={entry} resolver={resolver} />
                ) : (
                  <EventsRow entry={entry} resolver={resolver} />
                )}
              </React.Fragment>
            ))}
            {respondingActor && (
              <li
                data-slot="issue-responding-indicator"
                className="ton-row-enter my-0.5 flex min-w-0 items-center gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card/70 px-4 py-2"
              >
                <ActorAvatar
                  kind={respondingActor.kind === "captain" ? "bot" : "thread"}
                  name={respondingActor.name}
                  bot={respondingActor.bot}
                  threadCode={respondingActor.threadCode}
                  threadId={respondingActor.kind === "crew" && respondingActor.thread ? actorThreadId(respondingActor.thread) : undefined}
                  // Responding means its turn runs: the crew glyph is the loader (TON-138)
                  threadStatus={respondingActor.kind === "crew" ? "running" : undefined}
                  size={16}
                />
                {respondingActor.kind !== "crew" && (
                  <DotGridLoader size={9} label="Responding" className="text-foreground/75" />
                )}
                {respondingActor.kind === "crew" && respondingActor.thread ? (
                  <span className="flex min-w-0 items-center gap-1 overflow-hidden whitespace-nowrap text-caption">
                    <ThreadEntityChip
                      thread={respondingActor.thread}
                      variant="reference"
                      hideIcon
                      className="mx-0 min-w-0 shrink px-0 py-0 font-medium"
                    />
                    <TextShimmer tone="secondary" className="shrink-0 text-caption font-medium">
                      is responding…
                    </TextShimmer>
                  </span>
                ) : (
                  <TextShimmer tone="secondary" className="text-caption font-medium">
                    {`${respondingActor.name} is responding…`}
                  </TextShimmer>
                )}
              </li>
            )}
          </ol>
        )}
      </CollapsibleGroup>
    </section>
  );
}
