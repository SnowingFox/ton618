import * as React from "react";

/**
 * True inside a thread the caller can view but not change (TON-116). Controls that would change
 * the thread (edit, rewind, resume/stop tasks, setup fixes, plan/approval/question decisions)
 * read it and hide themselves; copy, scroll, open files and diffs stay. The server enforces the
 * same rule (403 `read_only`), so this only keeps the UI honest.
 */
export const ThreadReadOnlyContext = React.createContext(false);

export function useThreadReadOnly(): boolean {
  return React.useContext(ThreadReadOnlyContext);
}
