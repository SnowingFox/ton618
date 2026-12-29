import * as React from "react";
import { ChevronRight, PanelLeft } from "lucide-react";
import { Button, Pressable, cn } from "@ton618/ui";
import { FileName } from "../common/file-name";
import { TreeItemIcon } from "./tree-item-icon";

/** Set by the frame that has room for the tree beside the document. */
export const TreeBesideContext = React.createContext<{ open: boolean; toggle: () => void } | null>(null);

/** The one row above an open document: the way to it, and what can be done with it. */
export function DocumentHeader({ root, path, onFolder, children }: {
  /** The name of the place it is in. */
  root: string;
  path: string;
  /** Shows a folder of the trail in the tree ("" is the top). */
  onFolder?: (folder: string) => void;
  children?: React.ReactNode;
}): React.JSX.Element {
  const beside = React.useContext(TreeBesideContext);
  const trail = React.useRef<HTMLDivElement>(null);
  // Without room for all folders the nearest ones show.
  React.useLayoutEffect(() => { if (trail.current) trail.current.scrollLeft = trail.current.scrollWidth; });
  const parts = path.replace(/^\//, "").split("/");
  const name = parts.pop() || path;
  const folders = [{ label: root, folder: "" }, ...parts.map((label, i) => ({ label, folder: parts.slice(0, i + 1).join("/") }))];
  return (
    <div data-slot="document-header" className="flex h-9 shrink-0 items-center gap-0.5 border-b-[0.5px] border-border-1 pr-2 pl-3 max-sm:h-11">
      {beside && (
        <Button variant="ghost" size="icon-xs" aria-label={beside.open ? "Hide files" : "Show files"} aria-pressed={beside.open} title={beside.open ? "Hide files" : "Show files"} onClick={beside.toggle} className="-ml-1.5 mr-1 text-muted-foreground-2 hover:text-foreground">
          <PanelLeft strokeWidth={1.6} className="size-3.5" />
        </Button>
      )}
      <nav aria-label="Path" title={path} className="flex min-w-0 flex-1 items-center text-[12.5px] text-muted-foreground-2">
        <TreeItemIcon name={name} className="mr-1.5" />
        <div ref={trail} className="no-scrollbar scroll-fade-x flex min-w-0 shrink-[99] items-center overflow-x-auto [--scroll-fade-ramp:12px]">
          {folders.map(({ label, folder }) => (
            <React.Fragment key={folder}>
              <Pressable disabled={!onFolder} onClick={() => onFolder?.(folder)} className={cn("max-w-32 shrink-0 truncate rounded-[4px] py-0.5 transition-colors duration-100 disabled:opacity-100", onFolder && "hover:text-foreground")}>
                {label}
              </Pressable>
              <ChevronRight aria-hidden="true" strokeWidth={1.6} className="mx-0.5 size-3 shrink-0 text-muted-foreground-3" />
            </React.Fragment>
          ))}
        </div>
        <span aria-current="page" className="flex min-w-0 shrink text-foreground"><FileName name={name} /></span>
      </nav>
      {children}
    </div>
  );
}

/** A quiet icon action of the row above. */
export function DocumentAction({ label, icon: Icon, active, ...props }: {
  label: string;
  icon: React.ComponentType<{ className?: string; strokeWidth?: number }>;
  active?: boolean;
} & Omit<React.ComponentProps<typeof Button>, "children">): React.JSX.Element {
  return (
    <Button variant="ghost" size="icon-xs" aria-label={label} title={label} aria-pressed={active} {...props} className={cn("shrink-0 text-muted-foreground-2 hover:text-foreground", active && "bg-secondary text-foreground", props.className)}>
      <Icon strokeWidth={1.6} className="size-3.5" />
    </Button>
  );
}
