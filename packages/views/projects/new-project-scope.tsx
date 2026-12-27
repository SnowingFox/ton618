import * as React from "react";
import type { ProjectScope } from "@ton618/core";
import { ScopeChoice } from "../common/scope-choice";

/** Personal | Workspace in New project's footer, as in Add a device (TON-408). */
export function NewProjectScope({
  value,
  onChange,
  off,
  frozen,
}: {
  value: ProjectScope;
  onChange: (next: ProjectScope) => void;
  off?: Partial<Record<ProjectScope, string>>;
  /** A project is being created. */
  frozen?: boolean;
}): React.JSX.Element {
  return (
    <ScopeChoice slot="new-project-scope" value={value} onChange={onChange} off={off} frozen={frozen}>
      {value === "personal" ? (
        // One line. Where both don't fit, the first wraps out of sight: what admins see is always said.
        <span className="flex h-4 min-w-min flex-wrap content-end gap-x-1 overflow-hidden text-muted-foreground-3">
          <span className="whitespace-nowrap">Only you can open it.</span>
          <span className="whitespace-nowrap">Admins see its name</span>
        </span>
      ) : (
        <span className="truncate text-muted-foreground-3">Everyone in the workspace</span>
      )}
    </ScopeChoice>
  );
}
