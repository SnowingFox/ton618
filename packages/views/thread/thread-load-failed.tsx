import type * as React from "react";

/** The chat column of a thread the server refused, or could not send. */
export function ThreadLoadFailed({ message }: { message: string }): React.JSX.Element {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center">
      <p className="text-label font-medium text-destructive">Failed to load thread</p>
      <p className="text-caption text-muted-foreground-2">{message}</p>
    </div>
  );
}
