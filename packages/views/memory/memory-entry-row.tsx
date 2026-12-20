import * as React from "react";
import {
  Archive,
  ArchiveRestore,
  ChevronDown,
  ChevronRight,
  Pencil,
  Pin,
  PinOff,
  Trash2,
} from "lucide-react";
import type { CaptainMemory } from "@ton618/core";
import { Button, Markdown, cn } from "@ton618/ui";
import { MemoryEntryForm, type MemoryFormValues } from "./memory-entry-form";
import { formatMemoryAuthor, formatMemoryDate } from "./memory-model";

export interface MemoryEntryRowProps {
  entry: CaptainMemory;
  canEdit: boolean;
  busy?: boolean;
  onUpdate: (entryId: string, patch: Partial<MemoryFormValues & { archived: boolean }>) => Promise<void>;
  onDelete: (entryId: string) => Promise<void>;
}

/**
 * Single row inside a Memory kind group: shows summary, optional expandable detail, muted
 * author/source + date, and quiet inline edit / pin / archive / delete controls for editors.
 */
export function MemoryEntryRow({
  entry,
  canEdit,
  busy = false,
  onUpdate,
  onDelete,
}: MemoryEntryRowProps): React.JSX.Element {
  const [editing, setEditing] = React.useState(false);
  const [expanded, setExpanded] = React.useState(false);
  const [confirmDelete, setConfirmDelete] = React.useState(false);
  const [rowError, setRowError] = React.useState<string | null>(null);

  if (editing) {
    return (
      <div className="p-2">
        <MemoryEntryForm
          initial={{
            kind: entry.kind,
            text: entry.text,
            detail: entry.detail ?? "",
            pinned: entry.pinned,
          }}
          submitLabel="Save changes"
          busy={busy}
          error={rowError}
          onCancel={() => {
            setRowError(null);
            setEditing(false);
          }}
          onSubmit={async (values) => {
            setRowError(null);
            try {
              await onUpdate(entry.id, values);
              setEditing(false);
            } catch (err) {
              setRowError(err instanceof Error ? err.message : "Failed to save memory.");
            }
          }}
        />
      </div>
    );
  }

  const hasDetail = Boolean(entry.detail?.trim());
  const authorLabel = formatMemoryAuthor(entry);
  const dateLabel = formatMemoryDate(entry.updatedAt || entry.createdAt);

  return (
    <div
      data-slot="memory-entry-row"
      data-archived={entry.archived ? "true" : undefined}
      className={cn(
        "group flex flex-col gap-1 px-2.5 py-2 transition-colors hover:bg-row-hover/60",
        entry.archived && "opacity-65",
      )}
    >
      <div className="flex items-start gap-2">
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <div className="flex items-start gap-1.5">
            {entry.pinned && (
              <Pin
                className="mt-0.5 size-3 shrink-0 text-muted-foreground-1"
                aria-label="Pinned"
              />
            )}
            <p className="min-w-0 flex-1 break-words text-caption leading-snug text-foreground">
              {entry.text}
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-micro text-muted-foreground-3 tabular-nums">
            <span>{authorLabel}</span>
            {dateLabel && (
              <>
                <span aria-hidden="true">·</span>
                <span>{dateLabel}</span>
              </>
            )}
            {entry.archived && (
              <>
                <span aria-hidden="true">·</span>
                <span>Archived</span>
              </>
            )}
            {hasDetail && (
              <Button
                variant="ghost"
                size="xs"
                onClick={() => setExpanded((v) => !v)}
                className="ml-0.5 h-5 gap-0.5 px-1 text-micro text-muted-foreground-2"
              >
                {expanded ? (
                  <ChevronDown className="size-3" aria-hidden="true" />
                ) : (
                  <ChevronRight className="size-3" aria-hidden="true" />
                )}
                <span>{expanded ? "Hide detail" : "Detail"}</span>
              </Button>
            )}
          </div>
        </div>

        {canEdit && (
          <div
            className={cn(
              "flex shrink-0 items-center gap-0.5 transition-opacity",
              confirmDelete
                ? "opacity-100"
                : "opacity-65 sm:opacity-0 sm:group-hover:opacity-100 sm:group-focus-within:opacity-100",
            )}
          >
            {confirmDelete ? (
              <>
                <Button
                  variant="destructiveGhost"
                  size="xs"
                  disabled={busy}
                  onClick={async () => {
                    setRowError(null);
                    try {
                      await onDelete(entry.id);
                    } catch (err) {
                      setRowError(err instanceof Error ? err.message : "Failed to delete.");
                    } finally {
                      setConfirmDelete(false);
                    }
                  }}
                  className="h-6 px-1.5 text-micro"
                >
                  Delete
                </Button>
                <Button
                  variant="ghost"
                  size="xs"
                  disabled={busy}
                  onClick={() => setConfirmDelete(false)}
                  className="h-6 px-1.5 text-micro"
                >
                  Cancel
                </Button>
              </>
            ) : (
              <>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Edit memory"
                  title="Edit"
                  disabled={busy}
                  onClick={() => {
                    setRowError(null);
                    setEditing(true);
                  }}
                >
                  <Pencil className="size-3" aria-hidden="true" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={entry.pinned ? "Unpin memory" : "Pin memory"}
                  title={entry.pinned ? "Unpin" : "Pin"}
                  disabled={busy}
                  onClick={() => void onUpdate(entry.id, { pinned: !entry.pinned })}
                >
                  {entry.pinned ? (
                    <PinOff className="size-3" aria-hidden="true" />
                  ) : (
                    <Pin className="size-3" aria-hidden="true" />
                  )}
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={entry.archived ? "Restore memory" : "Archive memory"}
                  title={entry.archived ? "Restore" : "Archive"}
                  disabled={busy}
                  onClick={() => void onUpdate(entry.id, { archived: !entry.archived })}
                >
                  {entry.archived ? (
                    <ArchiveRestore className="size-3" aria-hidden="true" />
                  ) : (
                    <Archive className="size-3" aria-hidden="true" />
                  )}
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Delete memory"
                  title="Delete"
                  disabled={busy}
                  onClick={() => setConfirmDelete(true)}
                  className="hover:text-destructive"
                >
                  <Trash2 className="size-3" aria-hidden="true" />
                </Button>
              </>
            )}
          </div>
        )}
      </div>

      {expanded && hasDetail && (
        <div className="mt-1 rounded-md border-[0.5px] border-border-1 bg-secondary/35 px-2.5 py-2 text-caption text-foreground/90">
          <Markdown>{entry.detail ?? ""}</Markdown>
        </div>
      )}

      {rowError && (
        <p role="alert" className="text-micro text-destructive">
          {rowError}
        </p>
      )}
    </div>
  );
}
