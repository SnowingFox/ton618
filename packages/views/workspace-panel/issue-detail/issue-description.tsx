import * as React from "react";
import { ChevronDown, Pencil } from "lucide-react";
import { usePlatform, type Issue } from "@ton618/core";
import { Button, Markdown, Textarea, cn } from "@ton618/ui";
import { useIssuePatch } from "./issue-properties";

/** ~10 lines of caption text before the description folds. */
const COLLAPSED_MAX_PX = 168;

export function IssueDescription({ issue }: { issue: Issue }): React.JSX.Element {
  const platform = usePlatform();
  const { patch, pending } = useIssuePatch(issue);
  const [editing, setEditing] = React.useState(false);
  const [draft, setDraft] = React.useState("");
  const [expanded, setExpanded] = React.useState(false);
  const [overflows, setOverflows] = React.useState(false);
  const [fullHeight, setFullHeight] = React.useState<number>(COLLAPSED_MAX_PX);
  const bodyRef = React.useRef<HTMLDivElement>(null);
  const description = issue.description?.trim() ?? "";

  React.useEffect(() => {
    setEditing(false);
    setExpanded(false);
  }, [issue.id]);

  React.useLayoutEffect(() => {
    const el = bodyRef.current;
    if (!el) return;
    const measure = () => {
      const nextHeight = el.scrollHeight;
      setFullHeight(nextHeight);
      setOverflows(nextHeight > COLLAPSED_MAX_PX + 8);
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [description, editing]);

  const startEdit = () => {
    setDraft(issue.description ?? "");
    setEditing(true);
  };

  const save = () => {
    patch({ description: draft });
    setEditing(false);
  };

  if (editing) {
    return (
      <div className="flex flex-col gap-2">
        <Textarea
          autoFocus
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          rows={8}
          placeholder="Describe the issue (markdown supported)…"
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
              e.preventDefault();
              save();
            }
            if (e.key === "Escape") {
              e.preventDefault();
              setEditing(false);
            }
          }}
          className="min-h-[140px] font-mono text-micro leading-[17px]"
        />
        <div className="flex items-center justify-end gap-1.5">
          <Button type="button" variant="ghost" size="xs" onClick={() => setEditing(false)}>
            Cancel
          </Button>
          <Button variant="plate" type="button" size="xs" disabled={pending} onClick={save}>
            {pending ? "Saving…" : "Save"}
          </Button>
        </div>
      </div>
    );
  }

  if (!description) {
    return (
      <Button variant="ghost"
        type="button"
        onClick={startEdit}
        className="w-fit cursor-pointer text-caption text-muted-foreground-3 transition-colors hover:text-muted-foreground-1"
      >
        Add a description…
      </Button>
    );
  }

  const folded = overflows && !expanded;

  return (
    <div data-slot="issue-description" className="group/desc relative flex flex-col gap-1">
      <div
        ref={bodyRef}
        className="relative overflow-hidden text-label leading-[1.6] text-foreground/90 transition-[max-height] duration-200 ease-out"
        style={
          overflows
            ? { maxHeight: folded ? COLLAPSED_MAX_PX : Math.max(fullHeight, COLLAPSED_MAX_PX) }
            : undefined
        }
      >
        <Markdown onUrlClick={(url) => void platform.openExternal(url)}>{description}</Markdown>
        <div
          aria-hidden="true"
          className={cn(
            "pointer-events-none absolute inset-x-0 bottom-0 h-12 bg-gradient-to-b from-transparent to-panel transition-opacity duration-200",
            folded ? "opacity-100" : "opacity-0",
          )}
        />
      </div>
      {overflows && (
        <Button variant="ghost"
          type="button"
          onClick={() => setExpanded((v) => !v)}
          className="inline-flex h-6 w-fit cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          {expanded ? "Show less" : "Show more"}
          <ChevronDown
            className={cn("size-3 transition-transform duration-150", expanded && "rotate-180")}
          />
        </Button>
      )}
      <Button variant="ghost"
        type="button"
        onClick={startEdit}
        className="absolute -top-1 right-0 inline-flex h-6 cursor-pointer items-center gap-1 rounded-md bg-panel px-1.5 text-micro text-muted-foreground-2 opacity-0 shadow-plate transition-opacity group-hover/desc:opacity-100 hover:text-foreground focus-visible:opacity-100 pointer-coarse:opacity-100"
      >
        <Pencil className="size-3" />
        Edit
      </Button>
    </div>
  );
}
