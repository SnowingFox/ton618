import * as React from "react";
import { Button } from "@ton618/ui";

/** The server didn't say whether the thread can leave the cloud, so no device can be picked yet. */
export function MoveUnknown({ again }: { again: () => void }): React.JSX.Element {
  return (
    <>
      Couldn't check whether this thread can move.{" "}
      <Button type="button" variant="link" size="sm" className="h-auto p-0 text-caption" onClick={again}>
        Try again
      </Button>
    </>
  );
}
