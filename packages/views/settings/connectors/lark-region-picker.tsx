import * as React from "react";
import type { LarkDomain } from "@ton618/core";
import { cn } from "@ton618/ui";

/** Feishu (feishu.cn) or Lark (larksuite.com): where the user's team lives. */
export function RegionPicker({ value, onChange }: { value: LarkDomain; onChange: (r: LarkDomain) => void }): React.JSX.Element {
  const options: { id: LarkDomain; title: string; hint: string }[] = [
    { id: "feishu", title: "Feishu 飞书", hint: "feishu.cn" },
    { id: "lark", title: "Lark", hint: "larksuite.com" },
  ];
  return (
    <div role="radiogroup" className="grid grid-cols-2 gap-2">
      {options.map((o) => {
        const active = value === o.id;
        return (
          <button
            key={o.id}
            type="button"
            role="radio"
            aria-checked={active}
            onClick={() => onChange(o.id)}
            className={cn(
              "flex flex-col items-start gap-0.5 rounded-lg border-[0.5px] px-3 py-2.5 text-left transition-colors",
              active
                ? "border-foreground/60 bg-secondary text-foreground"
                : "border-border-2 text-muted-foreground-1 hover:bg-secondary/60",
            )}
          >
            <span className="flex w-full items-center justify-between text-label font-medium text-foreground">
              {o.title}
              <span
                aria-hidden="true"
                className={cn(
                  "grid size-3.5 place-items-center rounded-full border-[0.5px]",
                  active ? "border-foreground bg-foreground" : "border-border-3",
                )}
              >
                {active && <span className="size-1.5 rounded-full bg-background" />}
              </span>
            </span>
            <span className="font-mono text-micro text-muted-foreground-2">{o.hint}</span>
          </button>
        );
      })}
    </div>
  );
}

