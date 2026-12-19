import * as React from "react";
import { LogOut, Moon, Sun } from "lucide-react";
import { resolveThemeMode, useThemeStore } from "@ton618/core";
import { IconButton, BayerDitherCanvas, Button, Ton618Wordmark, cn } from "@ton618/ui";

/**
 * Quiet Bayer-dither backdrop for bare routes (onboarding, invitations, CLI
 * auth). Low ink and a radial mask keep the centre clear so the panel leads.
 */
export function BareRouteBackdrop(): React.JSX.Element {
  return (
    <BayerDitherCanvas
      from={0.2}
      to={0.0}
      slant={0.35}
      cell={3}
      className="inset-0 size-full text-foreground/[0.045] [mask-image:radial-gradient(ellipse_75%_65%_at_50%_50%,transparent_30%,black_95%)]"
    />
  );
}

/** Top chrome for bare routes: wordmark left, theme toggle + sign out right. */
export function BareRouteTopBar({
  onSignOut,
  signingOut = false,
}: {
  onSignOut?: () => void;
  signingOut?: boolean;
}): React.JSX.Element {
  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const resolvedTheme = resolveThemeMode(themeMode);

  return (
    <header className="relative z-10 flex h-14 shrink-0 items-center justify-between px-4 sm:px-8">
      <Ton618Wordmark markSize={18} className="text-label" />
      <div className="flex items-center gap-1">
        <IconButton
          type="button"
          variant="ghost"
          size="icon-sm"
          onClick={() => setThemeMode(resolvedTheme === "dark" ? "light" : "dark")}
          label={
            resolvedTheme === "dark" ? "Switch to light mode" : "Switch to dark mode"
          }
          className="text-muted-foreground-1 hover:text-foreground"
        >
          {resolvedTheme === "dark" ? (
            <Sun className="size-3.5" />
          ) : (
            <Moon className="size-3.5" />
          )}
        </IconButton>
        {onSignOut && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={signingOut}
            onClick={onSignOut}
            className="text-muted-foreground-1 hover:text-foreground"
          >
            <LogOut className="size-3.5" />
            <span>Sign out</span>
          </Button>
        )}
      </div>
    </header>
  );
}

/** Title + description block shared by every wizard step and bare-route panel. */
export function StepHeader({
  title,
  description,
  action,
  className,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  action?: React.ReactNode;
  className?: string;
}): React.JSX.Element {
  return (
    <div className={cn("flex flex-col gap-1", className)}>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <h1 className="min-w-0 text-title-lg font-semibold tracking-[-0.025em] text-foreground">
          {title}
        </h1>
        {action && <div className="flex shrink-0 items-center">{action}</div>}
      </div>
      {description && (
        <p className="text-caption leading-relaxed text-muted-foreground-2">
          {description}
        </p>
      )}
    </div>
  );
}

/** Bare-route panel: level-1 surface (card + hairline + sheet shadow). */
export const BARE_PANEL_CLASS =
  "flex w-full flex-col rounded-[var(--radius-panel)] border-[0.5px] border-card-hairline bg-card shadow-sheet";
