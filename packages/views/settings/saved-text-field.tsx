import * as React from "react";
import { Input, cn, toast } from "@ton618/ui";

/**
 * A field that saves itself: when it is left or with Enter. Escape brings the stored text back. Without a button nothing in the
 * row moves while somebody types.
 */
export function SavedTextField({
  value, onSave, normalize = (text) => text.trim(), required = false, className, ...props
}: Omit<React.ComponentProps<typeof Input>, "value" | "onChange" | "onBlur" | "onKeyDown"> & {
  value: string;
  onSave: (next: string) => Promise<unknown>;
  normalize?: (text: string) => string;
  /** An empty field goes back to the stored text. */
  required?: boolean;
}): React.JSX.Element {
  const [draft, setDraft] = React.useState<string | null>(null);
  const [saving, setSaving] = React.useState(false);

  const save = async () => {
    if (draft === null || saving) return;
    const next = normalize(draft);
    if (next === value || (required && !next)) return setDraft(null);
    setSaving(true);
    try {
      await onSave(next);
      setDraft(null);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "That didn't work. Try again.");
    } finally {
      setSaving(false);
    }
  };

  return (
    <Input
      {...props}
      value={draft ?? value}
      readOnly={saving || props.readOnly}
      onChange={(event) => setDraft(event.target.value)}
      onBlur={() => void save()}
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing) return;
        if (event.key === "Enter") event.currentTarget.blur();
        if (event.key === "Escape" && draft !== null) {
          event.stopPropagation();
          setDraft(null);
        }
      }}
      className={cn("h-7", className)}
    />
  );
}
