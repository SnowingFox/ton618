import type * as React from "react";

/**
 * Form-level ⌘↵ / Ctrl+↵: submit the form from any field, the way New issue does. Plain Enter
 * keeps its normal meaning (submit from a one-line input, newline in a textarea), and IME
 * composition is left alone. Attach as the `<form>`'s `onKeyDown`.
 */
export function submitOnModEnter(event: React.KeyboardEvent<HTMLFormElement>): void {
  if (event.key !== "Enter" || event.nativeEvent.isComposing || event.repeat) return;
  if (!(event.metaKey || event.ctrlKey)) return;
  event.preventDefault();
  event.currentTarget.requestSubmit();
}
