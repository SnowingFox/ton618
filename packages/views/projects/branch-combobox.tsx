import * as React from "react";
import { Check, GitBranch, Plus } from "lucide-react";
import type { BranchList } from "@ton618/core";
import { SpinningLoader, cn } from "@ton618/ui";
import { useIsPhone } from "../settings/responsive";
import {
  ComboboxFooterHints,
  ComboboxPopup,
  ComboboxSheetInput,
  useListCursor,
} from "./combobox";

export interface BranchOption {
  name: string;
  kind: "existing" | "remote" | "new";
  tags: string[];
}

/** Order: current, default, other local, remote-only — then filter by the typed text. */
export function buildBranchOptions(
  list: BranchList | undefined,
  typed: string,
): BranchOption[] {
  const seen = new Set<string>();
  const options: BranchOption[] = [];
  const add = (name: string | undefined, kind: BranchOption["kind"]) => {
    const clean = (name ?? "").replace(/^origin\//, "").trim();
    if (!clean || clean === "HEAD" || seen.has(clean)) return;
    seen.add(clean);
    const tags: string[] = [];
    if (list?.current && clean === list.current) tags.push("current");
    if (list?.defaultBranch && clean === list.defaultBranch) tags.push("default");
    options.push({ name: clean, kind, tags });
  };
  add(list?.current, "existing");
  add(list?.defaultBranch, "existing");
  for (const b of list?.branches ?? []) add(b, "existing");
  for (const b of list?.remoteBranches ?? []) add(b, "remote");

  const q = typed.trim().toLowerCase();
  const filtered = q
    ? options.filter((o) => o.name.toLowerCase().includes(q))
    : options;
  const exact = options.some((o) => o.name === typed.trim());
  if (typed.trim() && !exact && isValidBranchName(typed.trim())) {
    return [{ name: typed.trim(), kind: "new", tags: [] }, ...filtered];
  }
  return filtered;
}

export function isValidBranchName(name: string): boolean {
  if (!name || name.startsWith("-") || name.startsWith("/") || name.endsWith("/")) {
    return false;
  }
  if (name.endsWith(".lock") || name.includes("..") || name.includes("@{")) {
    return false;
  }
  return !/[\s~^:?*[\\\x00-\x1f\x7f]/.test(name);
}

export interface BranchComboboxProps {
  id?: string;
  branches: BranchList | undefined;
  loading?: boolean;
  value: string;
  onValueChange: (value: string) => void;
  disabled?: boolean;
  /** Hint shown when nothing is detected (e.g. not a git repo yet). */
  emptyHint?: string;
}

/**
 * Branch picker with detected current/default branch, candidate list, and free input for a
 * brand-new branch name (created from the default branch when the first thread starts).
 */
export function BranchCombobox({
  id,
  branches,
  loading,
  value,
  onValueChange,
  disabled,
  emptyHint,
}: BranchComboboxProps): React.JSX.Element {
  const isPhone = useIsPhone();
  const anchorRef = React.useRef<HTMLDivElement>(null);
  const [open, setOpen] = React.useState(false);
  const [typed, setTyped] = React.useState<string | null>(null);

  const filterText = typed ?? "";
  const options = React.useMemo(
    () => buildBranchOptions(branches, filterText),
    [branches, filterText],
  );
  const { active, setActive, move } = useListCursor(options.length, filterText);

  const selected = options.find((o) => o.name === value) ??
    buildBranchOptions(branches, "").find((o) => o.name === value);
  const isNew = Boolean(value) && !selected;

  const pick = (option: BranchOption) => {
    onValueChange(option.name);
    setTyped(null);
    setOpen(false);
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (!open) setOpen(true);
      else move(1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      move(-1);
    } else if (e.key === "Enter" && open) {
      e.preventDefault();
      const option = options[active];
      if (option) pick(option);
      else setOpen(false);
    } else if (e.key === "Escape" && open) {
      e.preventDefault();
      e.stopPropagation();
      setTyped(null);
      setOpen(false);
    }
  };

  return (
    <>
      <div
        ref={anchorRef}
        className={cn(
          "flex h-[var(--h-control-base)] min-w-0 items-center gap-2 rounded-md border border-input bg-field-bg px-2.5 transition-colors",
          "focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/30",
          disabled && "opacity-50",
        )}
      >
        <GitBranch className="size-3.5 shrink-0 text-muted-foreground-2" />
        <input
          id={id}
          role="combobox"
          aria-expanded={open}
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
          readOnly={isPhone}
          value={typed ?? value}
          placeholder={loading ? "Detecting branches…" : "main"}
          onChange={(e) => {
            setTyped(e.target.value);
            onValueChange(e.target.value);
            setOpen(true);
          }}
          onFocus={() => setOpen(true)}
          onClick={() => setOpen(true)}
          onBlur={() => {
            if (!isPhone) setTyped(null);
          }}
          onKeyDown={handleKeyDown}
          className="h-full min-w-0 flex-1 bg-transparent font-mono text-caption text-foreground outline-none placeholder:text-muted-foreground-2 disabled:cursor-not-allowed"
        />
        {loading ? (
          <SpinningLoader size={12} className="shrink-0 text-muted-foreground-2" />
        ) : selected?.tags.length ? (
          <span className="shrink-0 text-micro text-muted-foreground-2">
            {selected.tags.join(" · ")}
          </span>
        ) : isNew ? (
          <span className="shrink-0 text-micro text-muted-foreground-2">new</span>
        ) : null}
      </div>

      <ComboboxPopup
        open={open && !disabled}
        onOpenChange={(next) => {
          setOpen(next);
          if (!next) setTyped(null);
        }}
        anchorRef={anchorRef}
        items={options}
        activeIndex={active}
        onActiveIndexChange={setActive}
        onSelect={pick}
        getKey={(o) => `${o.kind}:${o.name}`}
        className="min-w-72"
        empty={
          <div className="px-2 py-5 text-center text-caption text-muted-foreground-2">
            {loading
              ? "Detecting branches…"
              : emptyHint ?? "No branches yet. Type a name to use a new branch."}
          </div>
        }
        footer={
          <ComboboxFooterHints
            hints={[
              { keys: "↑↓", label: "Move" },
              { keys: "↵", label: "Use branch" },
            ]}
          />
        }
        phone={{
          title: "Branch",
          input: (
            <ComboboxSheetInput
              value={typed ?? value}
              onChange={(e) => {
                setTyped(e.target.value);
                onValueChange(e.target.value);
              }}
              onKeyDown={handleKeyDown}
              placeholder="Search or name a new branch"
              className="font-mono"
              icon={<GitBranch className="size-4 shrink-0 text-muted-foreground-2" />}
              trailing={loading ? <SpinningLoader size={13} className="shrink-0 text-muted-foreground-2" /> : undefined}
            />
          ),
        }}
        renderItem={(option) => (
          <>
            {option.kind === "new" ? (
              <Plus className="size-3.5 shrink-0 text-muted-foreground-1" />
            ) : (
              <GitBranch className="size-3.5 shrink-0 text-muted-foreground-2" />
            )}
            <span className="min-w-0 flex-1 truncate font-mono text-caption">
              {option.kind === "new" ? (
                <>
                  <span className="font-sans text-muted-foreground-2">
                    New branch{" "}
                  </span>
                  {option.name}
                </>
              ) : (
                option.name
              )}
            </span>
            {option.tags.length > 0 && (
              <span className="shrink-0 text-micro text-muted-foreground-2">
                {option.tags.join(" · ")}
              </span>
            )}
            {option.kind === "remote" && (
              <span className="shrink-0 text-micro text-muted-foreground-3">
                remote
              </span>
            )}
            {option.name === value && option.kind !== "new" && (
              <Check className="size-3.5 shrink-0 text-foreground" />
            )}
          </>
        )}
      />
    </>
  );
}
