import type { AuthMe } from "../protocol/auth";
import type { Thread } from "../protocol/targets";

/**
 * What the signed-in caller may do on a thread (TON-116). The server enforces the same rules
 * (403 `read_only` / `owner_only`); the UI only reflects them.
 *  - `canEdit`: send, steer, cancel, decide, answer, edit, rewind, rename, pin, change model or
 *    runtime. The creator and editors.
 *  - `canShare`: change general access and editors. The creator and workspace owners/admins.
 *  - `canDelete`: the creator and workspace owners/admins.
 *  - `canArchive`: anyone who can edit, and workspace owners/admins (moderation).
 */
export interface ThreadAccess {
  canEdit: boolean;
  canShare: boolean;
  canDelete: boolean;
  canArchive: boolean;
  /** The caller created the thread. */
  isCreator: boolean;
  /** The caller is one of the thread's editors. */
  isEditor: boolean;
}

/** Everything allowed: the caller is unknown yet (loading) or the thread has no owner. */
export const FULL_THREAD_ACCESS: ThreadAccess = {
  canEdit: true,
  canShare: true,
  canDelete: true,
  canArchive: true,
  isCreator: true,
  isEditor: false,
};

type Caller = Pick<AuthMe, "kind" | "userId" | "role"> | undefined | null;

/**
 * threadAccess applies the TON-116 rules for `me` on `thread`. While `me` is unknown it grants
 * everything (the server still refuses), so the composer never flashes read-only on load.
 */
export function threadAccess(thread: Pick<Thread, "createdByUserId" | "editorUserIds"> | undefined, me: Caller): ThreadAccess {
  if (!thread || !me) return FULL_THREAD_ACCESS;
  const admin = me.kind === "local_owner" || me.role === "owner" || me.role === "admin";
  const creator = (thread.createdByUserId ?? "").trim();
  const uid = (me.userId ?? "").trim();
  if (!creator) {
    return { ...FULL_THREAD_ACCESS, isCreator: false };
  }
  const isCreator = uid !== "" && uid === creator;
  const isEditor = uid !== "" && !isCreator && (thread.editorUserIds ?? []).includes(uid);
  const canEdit = isCreator || isEditor;
  return {
    canEdit,
    canShare: isCreator || admin,
    canDelete: isCreator || admin,
    canArchive: canEdit || admin,
    isCreator,
    isEditor,
  };
}

/** True for the server's "you can view but not change this thread" error. */
export function isReadOnlyError(err: unknown): boolean {
  return typeof err === "object" && err !== null && "code" in err && (err as { code?: unknown }).code === "read_only";
}
