import * as React from "react";
import { Pressable, cn } from "@ton618/ui";

const TEXT = "min-w-0 whitespace-pre-wrap break-words text-caption text-foreground/85";

/** A waiting message's text: two lines, and all of it on a click when there is more. */
export function QueuedText({ text }: { text: string }) {
  const ref = React.useRef<HTMLDivElement>(null);
  const [open, setOpen] = React.useState(false);
  const [cut, setCut] = React.useState(false);
  const pressable = cut || open;

  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!el || open) return;
    const measure = () => setCut(el.scrollHeight > el.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [text, open, pressable]);

  if (!pressable) {
    return (
      <div ref={ref} data-slot="queued-text" className={cn(TEXT, "line-clamp-2")}>
        {text}
      </div>
    );
  }
  return (
    <Pressable
      nativeButton={false}
      render={<div ref={ref} />}
      data-slot="queued-text"
      aria-expanded={open}
      onClick={() => {
        // Selecting a part of the open text to copy it is not a click.
        if (open && window.getSelection()?.toString()) return;
        setOpen(!open);
      }}
      className={cn(TEXT, "rounded-sm select-text", !open && "line-clamp-2")}
    >
      {text}
    </Pressable>
  );
}
