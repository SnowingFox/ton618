import * as React from "react";
import { ChevronRight, Home, RotateCcw } from "lucide-react";
import { Button, ErrorBoundary, cn } from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";

interface CalmErrorFallbackProps {
  error: Error;
  reset: () => void;
  /** "route" fills the main panel; "app" fills the whole window. */
  variant?: "route" | "app" | "inline";
  title?: string;
}

/**
 * Restrained crash fallback: neutral ink, no red slabs. Offers Try again /
 * Reload / Go home and keeps the raw error tucked away in a disclosure.
 */
export function CalmErrorFallback({
  error,
  reset,
  variant = "route",
  title = "This view hit a snag",
}: CalmErrorFallbackProps): React.JSX.Element {
  const nav = useOptionalNavigation();
  const [showDetails, setShowDetails] = React.useState(false);

  const goHome = () => {
    if (nav) {
      nav.push("/new");
      reset();
    } else if (typeof window !== "undefined") {
      window.location.assign("/");
    }
  };

  const reload = () => {
    if (typeof window !== "undefined") window.location.reload();
  };

  if (variant === "inline") {
    return (
      <div
        role="alert"
        data-slot="inline-error"
        className="flex items-center gap-2 rounded-md px-2 py-1.5 text-micro text-muted-foreground-2"
      >
        <span className="size-1.5 shrink-0 rounded-full bg-muted-foreground-3" />
        <span className="min-w-0 flex-1 truncate">Couldn’t render this section</span>
        <Button variant="ghost"
          type="button"
          onClick={reset}
          className="shrink-0 cursor-pointer rounded-sm px-1 text-foreground/80 hover:bg-secondary hover:text-foreground"
        >
          Retry
        </Button>
      </div>
    );
  }

  return (
    <div
      role="alert"
      data-slot="route-error"
      className={cn(
        "flex w-full flex-1 items-center justify-center p-6",
        variant === "app" ? "h-dvh bg-chrome" : "min-h-[320px]",
      )}
    >
      <div className="flex w-full max-w-sm flex-col items-center gap-4 text-center">
        <div className="flex size-9 items-center justify-center rounded-full border border-border-2 bg-card text-muted-foreground-1 shadow-plate">
          <RotateCcw className="size-4" aria-hidden="true" />
        </div>
        <div className="flex flex-col gap-1">
          <h2 className="text-label font-medium text-foreground">{title}</h2>
          <p className="text-caption text-muted-foreground-1">
            Something went wrong while rendering. Your threads and running work
            are safe — try again, reload, or head back home.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button type="button" variant="outline" size="sm" onClick={reset}>
            Try again
          </Button>
          <Button type="button" variant="outline" size="sm" onClick={goHome}>
            <Home className="size-3.5" aria-hidden="true" />
            Go home
          </Button>
          <Button type="button" variant="outline" size="sm" onClick={reload}>
            <RotateCcw className="size-3.5" aria-hidden="true" />
            Reload
          </Button>
        </div>
        {error.message ? (
          <div className="w-full">
            <Button variant="ghost"
              type="button"
              onClick={() => setShowDetails((v) => !v)}
              className="mx-auto flex cursor-pointer items-center gap-1 text-micro text-muted-foreground-2 hover:text-foreground"
            >
              <ChevronRight
                className={cn(
                  "size-3 transition-transform duration-150",
                  showDetails && "rotate-90",
                )}
              />
              Details
            </Button>
            {showDetails && (
              <pre className="mt-2 max-h-32 w-full overflow-auto rounded-md border border-border-1 bg-section px-3 py-2 text-left font-mono text-micro break-words whitespace-pre-wrap text-muted-foreground-1">
                {error.message}
              </pre>
            )}
          </div>
        ) : null}
      </div>
    </div>
  );
}

function logBoundaryError(scope: string) {
  return (error: Error, info: React.ErrorInfo) => {
    // Keep a breadcrumb in devtools; the UI stays calm.
    console.error(`[ton618] ${scope} crashed:`, error, info.componentStack);
  };
}

export interface RouteErrorBoundaryProps {
  children: React.ReactNode;
  /** Defaults to the current pathname, so navigating away resets the boundary. */
  resetKey?: string;
}

/** Wraps the router outlet; resets automatically on route change. */
export function RouteErrorBoundary({
  children,
  resetKey,
}: RouteErrorBoundaryProps): React.JSX.Element {
  const nav = useOptionalNavigation();
  const key = resetKey ?? nav?.pathname ?? "";
  return (
    <ErrorBoundary
      resetKeys={[key]}
      onError={logBoundaryError("route")}
      fallback={(error, reset) => (
        <CalmErrorFallback error={error} reset={reset} variant="route" />
      )}
    >
      {children}
    </ErrorBoundary>
  );
}

/** Last-resort boundary around the whole shell (sidebar + panel). */
export function AppErrorBoundary({
  children,
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  const nav = useOptionalNavigation();
  return (
    <ErrorBoundary
      resetKeys={[nav?.pathname ?? ""]}
      onError={logBoundaryError("app")}
      fallback={(error, reset) => (
        <CalmErrorFallback
          error={error}
          reset={reset}
          variant="app"
          title="ton618 hit a snag"
        />
      )}
    >
      {children}
    </ErrorBoundary>
  );
}

/** Small boundary for self-contained widgets (sidebar sections, indicators). */
export function SectionErrorBoundary({
  children,
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  const nav = useOptionalNavigation();
  return (
    <ErrorBoundary
      resetKeys={[nav?.pathname ?? ""]}
      onError={logBoundaryError("section")}
      fallback={(error, reset) => (
        <CalmErrorFallback error={error} reset={reset} variant="inline" />
      )}
    >
      {children}
    </ErrorBoundary>
  );
}

/**
 * For render-less helpers (e.g. AppearanceSync): on error render nothing,
 * log it, and retry on the next route change — never blank the app.
 */
export function SilentErrorBoundary({
  children,
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  const nav = useOptionalNavigation();
  return (
    <ErrorBoundary
      resetKeys={[nav?.pathname ?? ""]}
      onError={logBoundaryError("silent")}
      fallback={null}
    >
      {children}
    </ErrorBoundary>
  );
}
