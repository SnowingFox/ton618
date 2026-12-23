import * as React from "react";
import type { ProjectScope } from "@ton618/core";
import { ScopeChoice } from "../common/scope-choice";

/** Personal | Workspace in New project's footer, as in Add a device (TON-408). */
export function NewProjectScope({
  value,
  onChange,
  off,
}: {
  value: ProjectScope;
  onChange: (next: ProjectScope) => void;
  off?: Partial<Record<ProjectScope, string>>;
}): React.JSX.Element {
  return (
    <ScopeChoice slot="new-project-scope" value={value} onChange={onChange} off={off}>
      <span className="truncate text-muted-foreground-3 max-sm:hidden">
        {value === "personal" ? "Only you can see it" : "Everyone in the workspace"}
      </span>
    </ScopeChoice>
  );
}
