import { registerClientStateResetListener } from "@ton618/core";
import { toast } from "@ton618/ui";

// They can name a private captain or a file, and the toaster outlives the page: they go with their reader.
const prefix = "deletion-";
let sequence = 0;
registerClientStateResetListener(() => {
  for (const notice of toast.getToasts()) {
    if (typeof notice.id === "string" && notice.id.startsWith(prefix)) toast.dismiss(notice.id);
  }
});

export function deletionNotice(kind: "error" | "message", text: string): void {
  toast[kind](text, { id: prefix + ++sequence });
}
