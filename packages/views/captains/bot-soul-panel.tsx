import * as React from "react";
import { ChevronRight, FileText, Pencil, RotateCw } from "lucide-react";
import {
  useBotMemory,
  useBotSoul,
  useSetBotSoul,
  useThread,
  type BotMemoryNote,
} from "@ton618/core";
import {
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Skeleton,
  Textarea,
  cn,
  toast,
} from "@ton618/ui";

/**
 * A bot's SOUL.md (editable) and MEMORY.md + memory/*.md (read-only), read from its home
 * folder on its runtime. Lives in the bot page's side panel.
 */
export function BotSoulMemory({ botId }: { botId: string }): React.JSX.Element {
  const soulQuery = useBotSoul(botId);
  const memoryQuery = useBotMemory(botId);
  const threadQuery = useThread(botId);
  const status = threadQuery.data?.thread.status;

  // The bot edits its own notes during a turn: re-read them when it goes idle.
  const prevStatus = React.useRef(status);
  React.useEffect(() => {
    if (prevStatus.current === "running" && status && status !== "running") {
      void soulQuery.refetch();
      void memoryQuery.refetch();
    }
    prevStatus.current = status;
  }, [status, soulQuery, memoryQuery]);

  const error = soulQuery.error ?? memoryQuery.error;
  if (error && !soulQuery.data && !memoryQuery.data) {
    return (
      <div className="mx-3 mt-1 mb-3 flex flex-col gap-2 rounded-lg border border-dashed border-border-2 px-3 py-3">
        <p className="text-caption text-foreground/85">Couldn’t read the captain’s home</p>
        <p className="line-clamp-4 text-micro break-words text-muted-foreground-2">
          {error.message}
        </p>
        <Button
          variant="outline"
          size="xs"
          className="self-start"
          onClick={() => {
            void soulQuery.refetch();
            void memoryQuery.refetch();
          }}
        >
          <RotateCw className="size-3" />
          Retry
        </Button>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-3 px-3 pt-1 pb-3">
      <SoulSection botId={botId} />
      <MemorySection botId={botId} />
    </div>
  );
}

function SectionHeader({
  title,
  meta,
  action,
}: {
  title: string;
  meta?: React.ReactNode;
  action?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex h-6 items-center gap-2">
      <span className="font-mono text-micro font-medium text-foreground">{title}</span>
      {meta && (
        <span className="min-w-0 flex-1 truncate text-micro text-muted-foreground-3 tabular-nums">
          {meta}
        </span>
      )}
      {!meta && <span className="flex-1" />}
      {action}
    </div>
  );
}

function SoulSection({ botId }: { botId: string }): React.JSX.Element {
  const soulQuery = useBotSoul(botId);
  const setSoul = useSetBotSoul();
  const [draft, setDraft] = React.useState<string | null>(null);
  const editing = draft !== null;
  const soul = soulQuery.data;

  const save = () => {
    if (draft === null) return;
    setSoul.mutate(
      { botId, soul: draft },
      {
        onSuccess: () => {
          setDraft(null);
          toast.success("SOUL.md saved", {
            description: "The captain reads it on its next turn.",
          });
        },
        onError: (err) => toast.error(err.message || "Could not save SOUL.md"),
      },
    );
  };

  return (
    <section className="flex flex-col gap-1.5">
      <SectionHeader
        title="SOUL.md"
        meta={soul?.starter ? "starter, written after the first exchange" : undefined}
        action={
          !editing && soul ? (
            <Button variant="ghost"
              type="button"
              onClick={() => setDraft(soul.soul)}
              aria-label="Edit SOUL.md"
              className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
            >
              <Pencil className="size-3" />
              Edit
            </Button>
          ) : null
        }
      />
      {soulQuery.isLoading || !soul ? (
        <Skeleton className="h-[120px] w-full rounded-md" />
      ) : editing ? (
        <div className="flex flex-col gap-1.5">
          <Textarea
            autoFocus
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                save();
              }
              if (e.key === "Escape") {
                e.preventDefault();
                setDraft(null);
              }
            }}
            spellCheck={false}
            aria-label="SOUL.md"
            className="max-h-[50vh] min-h-[160px] resize-y font-mono text-micro leading-[17px]"
          />
          <div className="flex items-center justify-end gap-1.5">
            <Button variant="ghost" size="xs" onClick={() => setDraft(null)}>
              Cancel
            </Button>
            <Button variant="plate" size="xs" onClick={save} disabled={setSoul.isPending}>
              {setSoul.isPending ? "Saving…" : "Save"}
            </Button>
          </div>
        </div>
      ) : (
        <pre className="max-h-[240px] overflow-y-auto rounded-md border border-border-1 bg-card/60 px-2.5 py-2 font-mono text-micro leading-[17px] break-words whitespace-pre-wrap text-foreground/90">
          {soul.soul.trim() || "(empty)"}
        </pre>
      )}
      {soul?.home && (
        <span
          title={soul.home}
          className="truncate font-mono text-[10px] leading-4 text-muted-foreground-3"
        >
          {soul.home}
        </span>
      )}
    </section>
  );
}

function MemorySection({ botId }: { botId: string }): React.JSX.Element {
  const memoryQuery = useBotMemory(botId);
  const memory = memoryQuery.data;
  const over = memory ? memory.lineCount > memory.lineCap : false;

  return (
    <section className="flex flex-col gap-1.5">
      <SectionHeader
        title="MEMORY.md"
        meta={
          memory ? (
            <span className={cn(over && "text-foreground")}>
              {memory.lineCount} / {memory.lineCap} lines
            </span>
          ) : undefined
        }
      />
      {memoryQuery.isLoading || !memory ? (
        <Skeleton className="h-[96px] w-full rounded-md" />
      ) : (
        <pre className="max-h-[260px] overflow-y-auto rounded-md border border-border-1 bg-card/60 px-2.5 py-2 font-mono text-micro leading-[17px] break-words whitespace-pre-wrap text-foreground/90">
          {memory.memory.trim() || "(empty)"}
        </pre>
      )}
      {over && (
        <span className="text-micro text-muted-foreground-2">
          Sessions load the first {memory?.lineCap} lines; the captain can still read the rest.
        </span>
      )}

      <SectionHeader
        title="memory/"
        meta={memory ? `${memory.notes.length} note${memory.notes.length === 1 ? "" : "s"}` : undefined}
      />
      <BotMemoryNotesList notes={memory?.notes} loading={memoryQuery.isLoading || !memory} />
    </section>
  );
}

/** Shared collapsible list of read-only `memory/*.md` topic notes. */
export function BotMemoryNotesList({
  notes,
  loading,
}: {
  notes: readonly BotMemoryNote[] | undefined;
  loading?: boolean;
}): React.JSX.Element {
  if (loading || !notes) {
    return <Skeleton className="h-7 w-full rounded-md" />;
  }
  if (notes.length === 0) {
    return (
      <p className="rounded-md border border-dashed border-border-2 px-2.5 py-2 text-micro text-muted-foreground-2">
        No notes yet. The captain keeps longer notes here as memory/&lt;topic&gt;.md.
      </p>
    );
  }
  return (
    <div className="flex flex-col gap-0.5">
      {notes.map((note) => (
        <NoteRow key={note.path} note={note} />
      ))}
    </div>
  );
}

function NoteRow({ note }: { note: BotMemoryNote }): React.JSX.Element {
  return (
    <Collapsible className="group/note">
      <CollapsibleTrigger
        render={
          <Button variant="ghost"
            type="button"
            className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 text-left transition-colors hover:bg-secondary"
          />
        }
      >
        <ChevronRight className="size-3 shrink-0 text-muted-foreground-3 transition-transform group-data-[open]/note:rotate-90" />
        <FileText className="size-3 shrink-0 text-muted-foreground-2" />
        <span className="min-w-0 flex-1 truncate font-mono text-micro text-foreground/85">
          {note.path.replace(/^memory\//, "")}
        </span>
        <span className="shrink-0 text-[10px] text-muted-foreground-3 tabular-nums">
          {formatBotFileBytes(note.size)}
        </span>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <pre className="mt-0.5 mb-1 ml-[22px] max-h-[240px] overflow-y-auto rounded-md border border-border-1 bg-card/60 px-2.5 py-2 font-mono text-micro leading-[17px] break-words whitespace-pre-wrap text-foreground/85">
          {note.content.trim() || "(empty)"}
          {note.truncated ? "\n…" : ""}
        </pre>
      </CollapsibleContent>
    </Collapsible>
  );
}

export function formatBotFileBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10 * 1024 ? 1 : 0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}
