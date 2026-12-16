/**
 * Field focus (TON-171, owner: 「输入框的 border…active 也没个过度的动画」). A field keeps its
 * 0.5px hairline; on focus the hairline darkens a step and a faint 3px halo fades in, both on
 * the fast duration with ease-out-quint, and instantly under reduced motion. Input, Textarea
 * and the Select trigger use it, and so does any hand-rolled field (search boxes, comboboxes),
 * so every field in the app focuses the same way.
 */
const FIELD_TRANSITION =
  "transition-[border-color,box-shadow,background-color] duration-fast ease-out-quint motion-reduce:transition-none"

/** For the focusable element itself (`<input>`, `<textarea>`, a trigger button). */
export const fieldFocus = `${FIELD_TRANSITION} focus-visible:border-(--focus-border) focus-visible:shadow-(--focus-halo)`

/** For a wrapper that draws the frame around an inner input (icon + input search fields). */
export const fieldFocusWithin = `${FIELD_TRANSITION} focus-within:border-(--focus-border) focus-within:shadow-(--focus-halo)`
