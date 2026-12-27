import { sameScope } from "@ton618/core";
import { toast } from "@ton618/ui";
import { readerNoticeIds } from "../common/reader-notices";

const nextId = readerNoticeIds("project-"); // they name projects and folders, also personal ones

export function projectNotice(kind: "success" | "error", text: string, description?: string, duration?: number): void {
  toast[kind](text, { id: nextId(), description, duration });
}

/** The notices for what the person does now. An answer that comes when another person or workspace is here says nothing. */
export function projectNotices(sameReader = sameScope()) {
  const say =
    (kind: "success" | "error") =>
    (...notice: [text: string, description?: string, duration?: number]) => {
      if (sameReader()) projectNotice(kind, ...notice);
    };
  const error = say("error");
  return { success: say("success"), error, failed: (err: Error) => error(err.message) };
}
