import * as React from "react";
import { Folder, Plus } from "lucide-react";
import type { ExecutionTarget } from "@ton618/core";
import { DotGridLoader, Kbd, Pressable, cn } from "@ton618/ui";
import { compactPath } from "../common/format";
import { MobileBack, PaletteFooter, PaletteInput, ROW } from "./new-project-palette";

/** Where a repository project is cloned on one more computer. */
export function CloneToStep({
  projectName,
  target,
  path,
  pending,
  onPathChange,
  onSubmit,
  onBack,
}: {
  projectName: string;
  target: ExecutionTarget | undefined;
  path: string;
  pending: boolean;
  onPathChange: (p: string) => void;
  onSubmit: () => void;
  onBack: () => void;
}): React.JSX.Element {
  return (
    <>
      <PaletteInput
        icon={<Folder className="size-4 shrink-0 text-muted-foreground-2" />}
        value={path}
        readOnly={pending}
        onChange={(e) => onPathChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            onSubmit();
          }
        }}
        aria-label="Clone into"
        className="font-mono text-label"
      />
      <div className="flex flex-col p-1.5">
        <Pressable
          type="button"
          onClick={onSubmit}
          disabled={pending || !path.trim()}
          className={cn(ROW, "bg-popover-hover")}
        >
          {pending ? (
            <DotGridLoader size={12} label="Cloning project" className="shrink-0" />
          ) : (
            <Plus className="size-4 shrink-0 text-muted-foreground-1" />
          )}
          <span className="min-w-0 flex-1 truncate text-foreground">
            Clone {projectName} here
          </span>
          <span className="shrink-0 truncate text-caption text-muted-foreground-2">
            {target?.name ?? "Machine"} · {compactPath(path)}
          </span>
          <Kbd>↵</Kbd>
        </Pressable>
        <div className="px-3 py-2 text-caption text-muted-foreground-2">
          An existing clone at this path is reused.
        </div>
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Clone" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}
