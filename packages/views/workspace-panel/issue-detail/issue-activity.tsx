import * as React from "react";
import {
  useCaptains,
  useIssueEvents,
  usePlatform,
  type IssueDetail,
  type IssueEventsFilter,
  type Thread,
} from "@ton618/core";
import {
  DotGridLoader,
  Markdown,
  SegmentedControl,
  SegmentedControlItem,
  Skeleton,
  TextShimmer,
  cn,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import {
  describeIssueEvent,
  groupActivity,
  type ActivityActor,
  type ActivityEntry,
} from "../issue-model";
import {
  ActorAvatar,
  BotAvatar,
  CollapsibleGroup,
  ExpandChevron,
  SectionHeader,
  ThreadChip,
  type BotIdentity,
} from "../issue-primitives";

const FILTERS: { id: IssueEventsFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "comments", label: "Comments" },
  { id: "agents", label: "Agents & captains" },
];

interface ActorResolver {
  bot: BotIdentity | null;
  botsById?: ReadonlyMap<string, BotIdentity>;
  crewById: ReadonlyMap<string, Pick<Thread, "id" | "code" | "title">>;
}

function resolveActor(actor: ActivityActor, r: ActorResolver) {
  if (actor.kind === "bot") {
    const bot =
      (actor.id && r.botsById?.get(actor.id)) ||
      (r.bot && (!actor.id || actor.id === r.bot.id) ? r.bot : null);
    return { name: actor.name || bot?.name || "Captain", bot, threadCode: undefined };
  }
  if (actor.kind === "thread") {
    const t = actor.id ? r.crewById.get(actor.id) : undefined;
    return {
      name: actor.name || t?.title || t?.code || "Crew thread",
      bot: null,
      threadCode: t?.code,
    };
  }
  if (actor.kind === "user") return { name: actor.name || "You", bot: null, threadCode: undefined };
  return { name: actor.name || "Ton618", bot: null, threadCode: undefined };
}

function EventsRow({
  entry,
  resolver,
}: {
  entry: Extract<ActivityEntry, { kind: "events" }>;
  resolver: ActorResolver;
}) {
  const [open, setOpen] = React.useState(false);
  const who = resolveActor(entry.actor, resolver);
  const single = entry.events.length === 1;
  const summary = single
    ? describeIssueEvent(entry.events[0]!)
    : `made ${entry.events.length} updates`;
  return (
    <li className="flex flex-col">
      <div className="flex min-h-7 items-start gap-2 py-1">
        <span className="flex h-[18px] items-center">
          <ActorAvatar
            kind={entry.actor.kind}
            name={who.name}
            bot={who.bot}
            threadCode={who.threadCode}
            size={16}
          />
        </span>
        <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-1 text-caption leading-[18px] text-muted-foreground-2">
          <span className="font-medium text-foreground/90">{who.name}</span>
          <span className="min-w-0">{summary}</span>
          <span className="text-muted-foreground-3">·</span>
          <span className="text-muted-foreground-3 tabular-nums">
            {formatRelativeTimeAgo(entry.createdAt)}
          </span>
        </div>
        {!single && (
          <button
            type="button"
            aria-expanded={open}
            aria-label={open ? "Hide updates" : "Show updates"}
            onClick={() => setOpen((v) => !v)}
            className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
          >
            <ExpandChevron open={open} />
          </button>
        )}
      </div>
      {!single && (
        <CollapsibleGroup open={open}>
          <ul className="mb-1 ml-[7px] flex flex-col gap-1 border-l-[0.5px] border-border-2 py-0.5 pl-[17px]">
            {entry.events.map((ev) => (
              <li key={ev.id} className="text-caption text-muted-foreground-2">
                {describeIssueEvent(ev)}
              </li>
            ))}
          </ul>
        </CollapsibleGroup>
      )}
    </li>
  );
}

function CommentCard({
  entry,
  resolver,
}: {
  entry: Extract<ActivityEntry, { kind: "comment" }>;
  resolver: ActorResolver;
}) {
  const platform = usePlatform();
  const who = resolveActor(entry.actor, resolver);
  return (
    <li className="py-1">
      <div className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card px-3 py-2.5">
        <div className="flex items-center gap-1.5 text-caption">
          <ActorAvatar
            kind={entry.actor.kind}
            name={who.name}
            bot={who.bot}
            threadCode={who.threadCode}
            size={16}
          />
          <span className="font-medium text-foreground">{who.name}</span>
          <span className="text-muted-foreground-3 tabular-nums">
            {formatRelativeTimeAgo(entry.createdAt)}
          </span>
        </div>
        <div className="text-label leading-[1.55] text-foreground/90">
          <Markdown onUrlClick={(url) => void platform.openExternal(url)}>{entry.body}</Markdown>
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
}

export function IssueActivity({
  issueId,
  detail,
  bot,
  botsById,
  crew,
  captainRunning,
}: {
  issueId: string;
  detail: IssueDetail;
  bot: BotIdentity | null;
  botsById?: ReadonlyMap<string, BotIdentity>;
  crew: readonly Thread[];
  /** Explicit override when the caller already knows the owning Captain is running. */
  captainRunning?: boolean;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(true);
  const [filter, setFilter] = React.useState<IssueEventsFilter>("all");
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

  const resolver: ActorResolver = React.useMemo(
    () => ({ bot, botsById, crewById: new Map(crew.map((t) => [t.id, t])) }),
    [bot, botsById, crew],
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

  const loading = eventsQuery.isLoading && !detail.events?.length;

  return (
    <section data-slot="issue-activity" className="flex flex-col gap-1.5">
      <SectionHeader label="Activity" open={open} onToggle={() => setOpen((v) => !v)} />
      <CollapsibleGroup open={open}>
        <div className="flex flex-col gap-1.5 pt-0.5">
          <SegmentedControl aria-label="Activity filter" className="my-0.5">
            {FILTERS.map((f) => (
              <SegmentedControlItem
                key={f.id}
                active={filter === f.id}
                onClick={() => setFilter(f.id)}
                className="h-6 px-2 text-micro"
              >
                {f.label}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
          {loading ? (
            <div className="flex flex-col gap-2 py-1" aria-hidden="true">
              {[40, 52, 32].map((w, i) => (
                <div key={i} className="flex items-center gap-2">
                  <Skeleton className="size-4 rounded-full" />
                  <Skeleton className="h-3 rounded-[3px]" style={{ width: `${w}%` }} />
                </div>
              ))}
            </div>
          ) : entries.length === 0 && !respondingActor ? (
            <p className="px-0.5 py-1 text-caption text-muted-foreground-3">
              {filter === "comments" ? "No comments yet." : "No activity yet."}
            </p>
          ) : (
            <ol className={cn("flex flex-col")}>
              {entries.map((entry) =>
                entry.kind === "comment" ? (
                  <CommentCard key={entry.id} entry={entry} resolver={resolver} />
                ) : (
                  <EventsRow key={entry.id} entry={entry} resolver={resolver} />
                ),
              )}
              {respondingActor && (
                <li
                  data-slot="issue-responding-indicator"
                  className="ton-row-enter flex items-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/70 px-2.5 py-2 mt-1"
                >
                  {respondingActor.kind === "captain" && respondingActor.bot ? (
                    <BotAvatar bot={respondingActor.bot} size={16} />
                  ) : (
                    <ThreadChip
                      code={respondingActor.threadCode}
                      title={respondingActor.name}
                      size={16}
                    />
                  )}
                  <DotGridLoader size={9} label="Responding" className="text-foreground/75" />
                  <TextShimmer tone="secondary" className="text-caption font-medium">
                    {`${respondingActor.name} is responding…`}
                  </TextShimmer>
                </li>
              )}
            </ol>
          )}
        </div>
      </CollapsibleGroup>
    </section>
  );
}
