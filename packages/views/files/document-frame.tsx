import * as React from "react";
import { cn } from "@ton618/ui";
import { TreeBesideContext } from "./document-header";

/** From this width on the tree stands beside the document; below it the tree is a tab of its own. */
export const TREE_BESIDE_MIN_WIDTH = 620;

/** Somebody who closed the tree doesn't get it back with the next file. */
let hidden = false;

/** A double click in a tree: the first click brought this document, the second one lands on it. */
const DOUBLE_CLICK_MS = 600;

/** An open document, with the tree it came from beside it as soon as the panel is wide enough. */
export function DocumentFrame({ tree, shown, onKeep, children }: { tree: React.ReactNode; /** The tab that is shown. */ shown: string; onKeep: () => void; children: React.ReactNode }): React.JSX.Element {
  const box = React.useRef<HTMLDivElement>(null);
  const [wide, setWide] = React.useState(false);
  const [open, setOpen] = React.useState(!hidden);
  React.useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => setWide(el.clientWidth >= TREE_BESIDE_MIN_WIDTH);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const since = React.useRef(0);
  React.useLayoutEffect(() => { since.current = performance.now(); }, [shown]);
  const onDoubleClickCapture = (event: React.MouseEvent) => {
    if (performance.now() - since.current > DOUBLE_CLICK_MS) return;
    event.preventDefault();
    window.getSelection()?.removeAllRanges();
    onKeep();
  };
  const beside = React.useMemo(() => wide ? { open, toggle: () => { hidden = open; setOpen(!open); } } : null, [wide, open]);
  return (
    <TreeBesideContext.Provider value={beside}>
      <div ref={box} data-slot="document-frame" onDoubleClickCapture={onDoubleClickCapture} className="flex min-h-0 min-w-0 flex-1 overflow-hidden">
        {wide && open && <div data-slot="document-tree" className={cn("flex w-60 shrink-0 flex-col border-r-[0.5px] border-border-1")}>{tree}</div>}
        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">{children}</div>
      </div>
    </TreeBesideContext.Provider>
  );
}
