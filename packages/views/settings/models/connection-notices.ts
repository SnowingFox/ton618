import { registerClientStateResetListener, sameScope } from "@ton618/core";
import { toast } from "@ton618/ui";

// Notifications can name a private endpoint. The global toaster outlives the
// Settings page, so remove its existing notices as well as ignoring late ones.
const prefix = "model-connection-";
let sequence = 0;
registerClientStateResetListener(() => {
  for (const notice of toast.getToasts()) {
    if (typeof notice.id === "string" && notice.id.startsWith(prefix)) toast.dismiss(notice.id);
  }
});

export function connectionNotices(current = sameScope()) {
  const show = (kind: "success" | "error", message: string) => {
    if (current()) toast[kind](message, { id: prefix + ++sequence });
  };
  return {
    success: (message: string) => show("success", message),
    error: (message: string) => show("error", message),
    persistentError: (message: string) => {
      if (current()) toast.error(message, { id: prefix + ++sequence, duration: Infinity, closeButton: true });
    },
  };
}
