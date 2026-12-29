import * as React from "react";
import { ImageUp, Trash2 } from "lucide-react";
import { Button, toast } from "@ton618/ui";
import { pictureFromFile } from "./picture-model";

/** The right side of a picture row: the picture, choose another one, and take it away. */
export function PictureControl({
  label, children, busy, hasPicture, canChange = true, onChange,
}: {
  /** "picture" or "logo". */
  label: string;
  children: React.ReactNode;
  busy: boolean;
  hasPicture: boolean;
  canChange?: boolean;
  /** The new picture in base64, or null to take it away. */
  onChange: (picture: string | null) => void;
}): React.JSX.Element {
  const input = React.useRef<HTMLInputElement>(null);
  return (
    <>
      {children}
      {canChange && (
        <>
          <input
            ref={input}
            type="file"
            accept="image/*"
            className="hidden"
            aria-label={`Choose a ${label}`}
            onChange={(event) => {
              const file = event.target.files?.[0];
              event.target.value = ""; // the same file can be chosen again
              if (file) void pictureFromFile(file).then(onChange, (err: Error) => toast.error(err.message));
            }}
          />
          <span className="-mr-1.5 flex items-center text-muted-foreground-1">
            {hasPicture && (
              <Button size="icon-sm" variant="ghost" aria-label={`Remove the ${label}`} disabled={busy} onClick={() => onChange(null)}>
                <Trash2 />
              </Button>
            )}
            <Button size="icon-sm" variant="ghost" aria-label={`Change the ${label}`} disabled={busy} onClick={() => input.current?.click()}>
              <ImageUp />
            </Button>
          </span>
        </>
      )}
    </>
  );
}
