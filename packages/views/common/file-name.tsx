import * as React from "react";

/** Leave the extension visible when the basename has to shrink. */
export function FileName({ name }: { name: string }): React.JSX.Element {
  const dot = name.lastIndexOf(".");
  const suffix = dot > 0 && name.length - dot <= 12 ? name.slice(dot) : "";
  return (
    <span className="flex min-w-0 items-baseline" title={name}>
      <span className="truncate">{suffix ? name.slice(0, dot) : name}</span>
      {suffix && <span className="shrink-0">{suffix}</span>}
    </span>
  );
}
