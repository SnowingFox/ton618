import type { AuthMe } from "@ton618/core";
import { cn } from "@ton618/ui";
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
  size: 16 | 32 | 40;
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
        size === 16 ? "text-[8px]" : size === 32 ? "text-caption" : "text-[14px]",
      )}
      style={{ ...identityTint(person?.userId || name), width: size, height: size }}
    >
      {initials.toUpperCase()}
    </span>
  );
}

export function WorkspaceBadge({ name, className }: { name: string; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-flex size-[18px] shrink-0 items-center justify-center rounded-[5px] border-[0.5px] border-border-1 text-[11px] font-semibold",
        className,
      )}
      style={identityTint(name)}
    >
      {Array.from(name.trim())[0]?.toUpperCase()}
    </span>
  );
}
