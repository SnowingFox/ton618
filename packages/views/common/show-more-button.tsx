import * as React from "react";
import { Pressable, cn, type PressableProps } from "@ton618/ui";

/**
 * The quiet "Show N more" row at the end of a paged list, in the same style as the Overview
 * sections (muted caption text, light hover wash, tabular digits).
 */
export function ShowMoreButton({
  count,
  onClick,
  className,
  ...rest
}: {
  /** How many rows the click reveals. */
  count: number;
  onClick: () => void;
  className?: string;
} & Omit<PressableProps, "children" | "onClick" | "type" | "className">): React.JSX.Element {
  return (
    <Pressable
      type="button"
      onClick={onClick}
      className={cn(
        "mt-0.5 w-fit rounded-md px-1.5 py-1 text-caption font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums",
        className,
      )}
      {...rest}
    >
      {`Show ${count} more`}
    </Pressable>
  );
}
