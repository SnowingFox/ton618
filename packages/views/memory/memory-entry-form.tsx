import * as React from "react";
import { Pin } from "lucide-react";
import { CAPTAIN_MEMORY_KINDS, type CaptainMemoryKind } from "@ton618/core";
import {
  Button,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Textarea,
  cn,
} from "@ton618/ui";
import { MEMORY_KIND_META } from "./memory-model";

export interface MemoryFormValues {
  kind: CaptainMemoryKind;
  text: string;
  detail: string;
  pinned: boolean;
}

export interface MemoryEntryFormProps {
  initial?: Partial<MemoryFormValues>;
  submitLabel?: string;
  busy?: boolean;
  error?: string | null;
  onSubmit: (values: MemoryFormValues) => void | Promise<void>;
  onCancel: () => void;
  className?: string;
}

/**
 * Inline form shared by "Add memory" and row-level inline editing.
 * Uses only @ton618/ui primitives (Select, Input, Textarea, Button).
 */
export function MemoryEntryForm({
  initial,
  submitLabel = "Save",
  busy = false,
  error,
  onSubmit,
  onCancel,
  className,
}: MemoryEntryFormProps): React.JSX.Element {
  const [kind, setKind] = React.useState<CaptainMemoryKind>(initial?.kind ?? "decision");
  const [text, setText] = React.useState(initial?.text ?? "");
  const [detail, setDetail] = React.useState(initial?.detail ?? "");
  const [pinned, setPinned] = React.useState(Boolean(initial?.pinned));
  const [showDetail, setShowDetail] = React.useState(Boolean(initial?.detail?.trim()));
  const [localError, setLocalError] = React.useState<string | null>(null);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const clean = text.trim();
    if (!clean) {
      setLocalError("Enter a one-line summary.");
      return;
    }
    if (/[\r\n]/.test(clean)) {
      setLocalError("Summary must be a single line; put longer notes in detail.");
      return;
    }
    setLocalError(null);
    void onSubmit({
      kind,
      text: clean,
      detail: detail.trim(),
      pinned,
    });
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      onCancel();
    }
  };

  const displayError = localError || error;

  return (
    <form
      onSubmit={handleSubmit}
      onKeyDown={handleKeyDown}
      data-slot="memory-entry-form"
      className={cn(
        "flex flex-col gap-2 rounded-lg border-[0.5px] border-border-2 bg-card p-2.5",
        className,
      )}
    >
      <div className="flex flex-wrap items-center gap-1.5">
        <Select
          value={kind}
          onValueChange={(val) => {
            if (val && CAPTAIN_MEMORY_KINDS.includes(val as CaptainMemoryKind)) {
              setKind(val as CaptainMemoryKind);
            }
          }}
        >
          <SelectTrigger size="sm" aria-label="Memory kind" className="h-7 w-[124px] text-caption">
            <SelectValue>{MEMORY_KIND_META[kind].label}</SelectValue>
          </SelectTrigger>
          <SelectContent align="start">
            {CAPTAIN_MEMORY_KINDS.map((k) => (
              <SelectItem key={k} value={k}>
                {MEMORY_KIND_META[k].label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        <Button
          type="button"
          variant={pinned ? "soft" : "ghost"}
          size="xs"
          aria-pressed={pinned}
          onClick={() => setPinned((p) => !p)}
          className="h-7 gap-1"
        >
          <Pin className="size-3" aria-hidden="true" />
          <span>{pinned ? "Pinned" : "Pin"}</span>
        </Button>

        {!showDetail && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => setShowDetail(true)}
            className="h-7 text-muted-foreground-2"
          >
            + Detail
          </Button>
        )}
      </div>

      <Input
        autoFocus
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          if (localError) setLocalError(null);
        }}
        placeholder="One-line decision, convention, preference, or learning..."
        maxLength={500}
        disabled={busy}
        aria-label="Memory summary"
        className="h-8 text-caption"
      />

      {showDetail && (
        <Textarea
          value={detail}
          onChange={(e) => setDetail(e.target.value)}
          placeholder="Optional detail (markdown) — loaded on demand, never put secrets here."
          rows={3}
          disabled={busy}
          aria-label="Memory detail"
          className="min-h-[64px] resize-y text-caption"
        />
      )}

      {displayError && (
        <p role="alert" className="text-micro text-destructive">
          {displayError}
        </p>
      )}

      <div className="flex items-center justify-end gap-1.5">
        <Button type="button" variant="ghost" size="xs" onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
        <Button type="submit" variant="plate" size="xs" disabled={busy || !text.trim()}>
          {busy ? "Saving..." : submitLabel}
        </Button>
      </div>
    </form>
  );
}
