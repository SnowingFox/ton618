import * as React from "react";
import {
  useIssueEvents,
  usePlatform,
  type IssueDetail,
  type IssueEventsFilter,
  type Thread,
} from "@ton618/core";
import {
  Markdown,
  SegmentedControl,
  SegmentedControlItem,
  Skeleton,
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
  ExpandChevron,
  SectionHeader,
  type BotIdentity,
} from "../issue-primitives";

const FILTERS: { id: IssueEventsFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "comments", label: "Comments" },
  { id: "agents", label: "Agents & bots" },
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
    return { name: actor.name || bot?.name || "Bot", bot, threadCode: undefined };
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
      {open && !single && (
        <ul className="mb-1 ml-[7px] flex flex-col gap-1 border-l-[0.5px] border-border-2 py-0.5 pl-[17px]">
          {entry.events.map((ev) => (
            <li key={ev.id} className="text-caption text-muted-foreground-2">
              {describeIssueEvent(ev)}
            </li>
          ))}
        </ul>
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
      <div className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card px-3 py-2.5 shadow-card">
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

export function IssueActivity({
  issueId,
  detail,
  bot,
  botsById,
  crew,
}: {
  issueId: string;
  detail: IssueDetail;
  bot: BotIdentity | null;
  botsById?: ReadonlyMap<string, BotIdentity>;
  crew: readonly Thread[];
}): React.JSX.Element {
  const [open, setOpen] = React.useState(true);
  const [filter, setFilter] = React.useState<IssueEventsFilter>("all");
  // The events endpoint may not exist yet on older servers: never retry, fall back to the detail.
  const eventsQuery = useIssueEvents(issueId, "all", { retry: false, staleTime: 5_000 });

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

  const loading = eventsQuery.isLoading && !detail.events?.length;

  return (
    <section data-slot="issue-activity" className="flex flex-col gap-1.5">
      <SectionHeader label="Activity" open={open} onToggle={() => setOpen((v) => !v)} />
      {open && (
        <>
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
          ) : entries.length === 0 ? (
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
            </ol>
          )}
        </>
      )}
    </section>
  );
}
