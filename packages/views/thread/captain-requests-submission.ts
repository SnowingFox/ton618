import { getCoreStorageAdapter, newId, type IssueAnswerItem, type IssueAnswerSubmission } from "@ton618/core";

/**
 * Submissions whose outcome is unknown (TON-387): the id and the exact answers, one storage key each,
 * stored before the first request and removed on a clear answer from the server. Sending one again
 * uses the same id, so the server answers and wakes only once. Signing out removes them.
 */
export const REQUEST_SUBMISSION_PREFIX = "needs-you-submission:";

const keyOf = (captainId: string, id: string) => `${REQUEST_SUBMISSION_PREFIX}${captainId}:${id}`;

export function startSubmission(captainId: string, items: IssueAnswerItem[]): IssueAnswerSubmission {
  const submission = { id: newId(), items };
  getCoreStorageAdapter().setItem(keyOf(captainId, submission.id), JSON.stringify(items));
  return submission;
}

export function forgetSubmission(captainId: string, id: string): void {
  getCoreStorageAdapter().removeItem(keyOf(captainId, id));
}

export function unknownSubmissions(captainId: string): IssueAnswerSubmission[] {
  const prefix = keyOf(captainId, "");
  return getCoreStorageAdapter().keys().filter((key) => key.startsWith(prefix)).sort().flatMap((key) => {
    try {
      const items = JSON.parse(getCoreStorageAdapter().getItem(key) ?? "null") as IssueAnswerItem[] | null;
      const valid = Array.isArray(items) && items.every((i) => typeof i?.issueId === "string" && typeof i.askId === "string");
      return valid && items.length > 0 ? [{ id: key.slice(prefix.length), items }] : [];
    } catch {
      return [];
    }
  });
}
