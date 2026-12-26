import * as React from "react";
import { Check, Plus, Search } from "lucide-react";
import type { ExecutionTarget } from "@ton618/core";
import { Pressable, cn } from "@ton618/ui";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind, getDevboxSubtitle } from "../devboxes/devbox-utils";
import { MobileBack, PaletteFooter, PaletteInput, ROW, SectionLabel, SkeletonRows, StatusDot, listKeys, useCursor } from "./new-project-palette";

/** Which of the person's computers. */
export function MachineStep({
  machines,
  loading,
  selectedId,
  title,
  exclude,
  onPick,
  onBack,
  onAddDevice,
}: {
  machines: readonly ExecutionTarget[];
  loading: boolean;
  selectedId?: string;
  title: string;
  exclude?: ReadonlySet<string>;
  onPick: (target: ExecutionTarget) => void;
  onBack: () => void;
  onAddDevice: () => void;
}): React.JSX.Element {
  const [query, setQuery] = React.useState("");
  const list = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return machines
      .filter((m) => !exclude?.has(m.id))
      .filter(
        (m) =>
          !q ||
          m.name.toLowerCase().includes(q) ||
          getDevboxSubtitle(m).toLowerCase().includes(q),
      )
      // Online first; stable by name.
      .sort(
        (a, b) =>
          Number(b.status === "online") - Number(a.status === "online") ||
          a.name.localeCompare(b.name),
      );
  }, [machines, query, exclude]);
  const firstSelectable = Math.max(0, list.findIndex((m) => m.id === selectedId && m.status === "online"));
  const cursor = useCursor(list.length, query);
  React.useEffect(() => {
    cursor.setActive(firstSelectable);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const pick = (it: ExecutionTarget | undefined) => {
    if (it?.status === "online") onPick(it);
  };

  return (
    <>
      <PaletteInput
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) =>
          listKeys(e, cursor, { enter: () => pick(list[cursor.active]) })
        }
        placeholder="Search machines"
        aria-label="Search machines"
      />
      <div
        role="listbox"
        aria-label={title}
        className="no-scrollbar flex max-h-[min(360px,50dvh)] flex-col overflow-y-auto p-1.5 max-sm:max-h-none max-sm:flex-1"
      >
        <SectionLabel>{title}</SectionLabel>
        {loading ? (
          <SkeletonRows count={2} />
        ) : (
          list.map((it, i) => {
            const online = it.status === "online";
            return (
              <div
                key={it.id}
                role="option"
                aria-selected={cursor.active === i}
                aria-disabled={!online || undefined}
                data-index={i}
                onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
                onClick={() => pick(it)}
                className={cn(
                  ROW,
                  cursor.active === i && online && "bg-popover-hover",
                  !online && "cursor-default opacity-50",
                )}
              >
                <DevboxKindIcon kind={getDevboxKind(it)} className="size-4 shrink-0 text-muted-foreground-1" />
                <span className="min-w-0 flex-1 truncate">
                  <span className="text-foreground">{it.name}</span>
                  <span className="ml-2 text-caption text-muted-foreground-3">{getDevboxSubtitle(it)}</span>
                </span>
                <span className="flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
                  <StatusDot online={online} />
                  {!online && "Offline"}
                </span>
                <Check
                  className={cn(
                    "size-3.5 shrink-0 text-foreground",
                    it.id === selectedId ? "opacity-100" : "opacity-0",
                  )}
                />
              </div>
            );
          })
        )}
        {!loading && list.length === 0 && (
          <div className="flex items-center gap-3 px-3 py-3 text-caption text-muted-foreground-2">
            <span className="flex-1">
              {machines.length === 0 ? "No machine yet." : "No machine matches."}
            </span>
          </div>
        )}
        {!loading && (
          <Pressable
            type="button"
            onClick={onAddDevice}
            className={cn(
              ROW,
              "text-muted-foreground-1 hover:bg-popover-hover hover:text-foreground",
            )}
          >
            <Plus className="size-4 shrink-0" />
            <span>Add a device</span>
          </Pressable>
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Choose" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}
