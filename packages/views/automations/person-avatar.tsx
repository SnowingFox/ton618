import { UserRound } from "lucide-react";
import { cn } from "@galaxia/ui";

/** A person's picture, or a neutral person glyph when they have none (no letter tiles). */
export function PersonAvatar({ url, size = 16, className }: { url?: string; size?: number; className?: string }) {
  if (url) {
    return <img src={url} alt="" width={size} height={size} className={cn("shrink-0 rounded-full object-cover", className)} style={{ width: size, height: size }} />;
  }
  return (
    <span
      aria-hidden="true"
      className={cn("inline-flex shrink-0 items-center justify-center rounded-full bg-secondary text-muted-foreground-2", className)}
      style={{ width: size, height: size }}
    >
      <UserRound style={{ width: Math.round(size * 0.68), height: Math.round(size * 0.68) }} strokeWidth={1.75} />
    </span>
  );
}
