import * as React from "react";
import type { AuthMe } from "@ton618/core";
import { cn } from "@ton618/ui";
import type { Workspace } from "@ton618/core";
import { PersonAvatar, personFaceTint } from "../automations/person-avatar";

function identityTint(seed: string) {
  const { bg, ink } = personFaceTint(seed);
  return {
    backgroundColor: `color-mix(in oklab, var(--card), light-dark(${bg}, ${ink}) 70%)`,
    color: `light-dark(${ink}, ${bg})`,
  };
}

export function SettingsAvatar({ person, size }: {
  person?: Pick<AuthMe, "userId" | "name" | "email" | "avatarUrl">;
  size: 16 | 28 | 32;
}) {
  const name = person?.name?.trim() || person?.email?.split("@")[0];
  if (person?.avatarUrl || !name) {
    return <PersonAvatar url={person?.avatarUrl} seed={person?.userId} size={size} />;
  }
  const parts = name.split(/[\s._-]+/).filter(Boolean);
  const initials = parts.length > 1
    ? parts.slice(0, 2).map((part) => Array.from(part)[0]).join("")
    : Array.from(name).slice(0, 2).join("");
  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-flex shrink-0 items-center justify-center rounded-full font-medium",
        size === 16 ? "text-[8px]" : size === 28 ? "text-micro" : "text-caption",
      )}
      style={{ ...identityTint(person?.userId || name), width: size, height: size }}
    >
      {initials.toUpperCase()}
    </span>
  );
}

/** The logo of an organization, or its first letter. */
export function WorkspaceBadge({ workspace, className }: {
  workspace: Pick<Workspace, "name" | "logoUrl">;
  className?: string;
}): React.JSX.Element {
  const [failed, setFailed] = React.useState<string | null>(null);
  const shape = cn("size-[18px] shrink-0 rounded-[5px]", className);
  if (workspace.logoUrl && workspace.logoUrl !== failed) {
    return <img src={workspace.logoUrl} alt="" onError={() => setFailed(workspace.logoUrl ?? null)} className={cn(shape, "object-cover")} />;
  }
  return (
    <span
      aria-hidden="true"
      className={cn("inline-flex items-center justify-center border-[0.5px] border-border-1 text-micro font-semibold", shape)}
      style={identityTint(workspace.name)}
    >
      {Array.from(workspace.name.trim())[0]?.toUpperCase()}
    </span>
  );
}
