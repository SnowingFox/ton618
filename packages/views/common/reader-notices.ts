import { registerClientStateResetListener } from "@ton618/core";
import { toast } from "@ton618/ui";

/**
 * Ids for notices that can name something private. The toaster outlives the page, so notices with these ids go when another
 * person or workspace comes. A notice that comes late has to ask `sameScope()` first.
 */
export function readerNoticeIds(prefix: string): () => string {
  let sequence = 0;
  registerClientStateResetListener(() => {
    for (const notice of toast.getToasts()) {
      if (typeof notice.id === "string" && notice.id.startsWith(prefix)) toast.dismiss(notice.id);
    }
  });
  return () => prefix + ++sequence;
}
