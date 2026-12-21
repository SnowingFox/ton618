/**
 * Pure rules for the Device settings drawer (TON-331), kept out of the component so they are
 * testable without a DOM.
 */

type Confirmation = "remove" | "share" | "key" | null;

/**
 * Enter pressed while an input method is still composing (Chinese, Japanese, Korean) confirms
 * the composition, not the form. Safari reports keyCode 229 without `isComposing`.
 */
export function isImeEnter(event: { nativeEvent?: { isComposing?: boolean }; keyCode?: number }): boolean {
  return Boolean(event.nativeEvent?.isComposing) || event.keyCode === 229;
}

/**
 * A new sharing revision invalidates the reviewed draft. Close a pending Share confirmation so
 * it cannot reopen for a later pick without Save. Other dialogs are unaffected.
 */
export function shareDialogAfterRevision(open: Confirmation): Confirmation {
  return open === "share" ? null : open;
}
