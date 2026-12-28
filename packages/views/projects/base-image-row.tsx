import * as React from "react";
import { Input, SettingsRow } from "@ton618/ui";

/** The project's own base image for its cloud sandboxes (TON-610). Shown where a service can start one. */
export function BaseImageRow({
  shown,
  image,
  readOnly,
  onChange,
}: {
  shown: boolean;
  image: string;
  readOnly: boolean;
  onChange: (image: string) => void;
}): React.JSX.Element | null {
  if (!shown && !image) return null;
  return (
    <SettingsRow
      title="Base image"
      description="Used by services that can start one. Empty: the service's own."
      control={
        <Input
          aria-label="Base image"
          value={image}
          disabled={readOnly}
          onChange={(e) => onChange(e.target.value)}
          placeholder="registry.example.com/team/base:1"
          className="w-72 max-w-full font-mono text-caption"
        />
      }
    />
  );
}
