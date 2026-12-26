import type { CheckoutFix, FixButton, ProjectGitAddress, ProjectGitCheck } from "@ton618/core";

/** The reason without the settings page it ends with, when a button next to it goes there. */
export const gitCheckReason = ({ message, fix }: ProjectGitCheck): string => (fix ? message.replace(/: Settings → .*$/, "") : message);

export interface GitAddressView {
  /** The line under the field; undefined while the first check runs. */
  line?: string;
  problem: boolean;
  fix?: CheckoutFix;
  fixButton?: FixButton;
  /** The repository the fix is for: the folder's that the line is about, not always the project's. */
  fixAddress?: string;
  /** The folder's remote, when the person can save it with one click. */
  offer?: string;
  canSave: boolean;
  /** Saving would empty the address: the button says so. */
  clears: boolean;
  /** A check of what is saved or detected failed: "Check again" helps. */
  canRecheck: boolean;
}

/** What the Git address row of the project settings shows (TON-368). */
export function gitAddressView(input: {
  saved: string;
  draft: string;
  data?: ProjectGitAddress;
  loadError?: unknown;
  saveError?: unknown;
}): GitAddressView {
  const { saved, data, saveError } = input;
  const draft = input.draft.trim();
  const dirty = draft !== saved;
  const view: GitAddressView = {
    problem: false,
    canSave: dirty && data?.canEdit === true,
    clears: dirty && draft === "",
    canRecheck: false,
  };
  if (dirty && saveError) {
    const refused = (saveError as { details?: { gitCheck?: ProjectGitCheck } }).details?.gitCheck;
    const message = refused ? gitCheckReason(refused) : (saveError instanceof Error ? saveError.message : "The address couldn't be saved");
    return { ...view, problem: true, line: message, fix: refused?.fix, fixButton: refused?.fixButton, fixAddress: refused?.address };
  }
  if (view.clears) return { ...view, line: "New cloud threads will have no code to clone" };
  if (dirty) return { ...view, line: "Saved only if the cloud can clone it with your account" };
  if (!data) {
    return input.loadError ? { ...view, problem: true, canRecheck: true, line: "The address couldn't be checked" } : view;
  }
  const { check, detected, canEdit } = data;
  const offer = detected && canEdit && (saved || check.ok) ? detected : undefined;
  if (detected && check.ok) {
    return { ...view, offer, line: `${saved ? "The folder's remote is now" : "Not saved yet. The folder's remote is"} ${detected}` };
  }
  return { ...view, offer, line: gitCheckReason(check), problem: !check.ok, fix: check.fix, fixButton: check.fixButton, fixAddress: check.address, canRecheck: !check.ok };
}
