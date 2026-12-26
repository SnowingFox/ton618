import { toast } from "@ton618/ui";
import { readerNoticeIds } from "./reader-notices";

const nextId = readerNoticeIds("deletion-"); // they can name a private captain or a file

export function deletionNotice(kind: "error" | "message", text: string): void {
  toast[kind](text, { id: nextId() });
}
