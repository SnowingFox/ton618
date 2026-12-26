import { toast } from "@ton618/ui";
import { readerNoticeIds } from "../common/reader-notices";

const nextId = readerNoticeIds("project-"); // they name projects and folders, also personal ones

export function projectNotice(kind: "success" | "error", text: string, description?: string): void {
  toast[kind](text, { id: nextId(), description });
}
