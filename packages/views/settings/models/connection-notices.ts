import { sameScope } from "@ton618/core";
import { toast } from "@ton618/ui";
import { readerNoticeIds } from "../../common/reader-notices";

const nextId = readerNoticeIds("model-connection-"); // they can name a private endpoint

export function connectionNotices(current = sameScope()) {
  const show = (kind: "success" | "error", message: string) => {
    if (current()) toast[kind](message, { id: nextId() });
  };
  return {
    success: (message: string) => show("success", message),
    error: (message: string) => show("error", message),
    persistentError: (message: string) => {
      if (current()) toast.error(message, { id: nextId(), duration: Infinity, closeButton: true });
    },
  };
}
