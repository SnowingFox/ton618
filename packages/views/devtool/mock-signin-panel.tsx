import * as React from "react";
import { useAuthProviders, useDevAuthLogin, useDevPersonas, type DevPersona } from "@ton618/core";
import {
  Button, Skeleton, cn } from "@ton618/ui";
import { mockLandingRoute } from "./folders";

/**
 * Developer mock sign-in on /signin: a separated, dashed section with the preset personas.
 * Renders nothing unless the server reports devAuth (TON618_DEV_AUTH, `make dev-mock`), so real
 * deployments never show it. Mounted from signin-page.tsx.
 */
export function MockSignInPanel({ className }: { className?: string }): React.JSX.Element | null {
  const providers = useAuthProviders({ retry: false });
  const enabled = providers.data?.devAuth === true;
  const personas = useDevPersonas(enabled);
  const login = useDevAuthLogin();
  const [pending, setPending] = React.useState<string | null>(null);
  const [error, setError] = React.useState<string | null>(null);

  if (!enabled) return null;

  const signIn = (persona: DevPersona) => {
    setPending(persona.id);
    setError(null);
    login.mutate(
      { persona: persona.id },
      {
        onSuccess: () => {
          // A full load starts the new identity with a clean cache and sockets.
          window.location.assign(mockLandingRoute(persona, persona.onboarded));
        },
        onError: (err) => {
          setPending(null);
          setError(err.message);
        },
      },
    );
  };

  return (
    <section
      aria-label="Developer mock sign-in"
      data-testid="mock-signin-panel"
      className={cn(
        "flex flex-col gap-2.5 rounded-[var(--radius-card)] border border-dashed border-border-3 p-3",
        className,
      )}
    >
      <div className="flex items-center gap-2">
        <span className="rounded-[var(--radius-kbd)] border border-border-2 px-1.5 py-px font-mono text-[10px] font-semibold tracking-[0.1em] text-muted-foreground-1">
          DEV
        </span>
        <span className="text-caption font-medium text-foreground">Developer mock sign-in</span>
      </div>
      <p className="text-micro text-muted-foreground-2">
        Local only. Mock users live in @mock.ton618.test and are never real accounts.
      </p>
      {personas.isLoading ? (
        <div className="grid grid-cols-2 gap-1.5" aria-hidden="true">
          {Array.from({ length: 8 }, (_, i) => (
            <Skeleton key={i} className="h-8 w-full rounded-md" />
          ))}
        </div>
      ) : (
        <div className="grid grid-cols-2 gap-1.5">
          {(personas.data?.personas ?? []).map((p) => (
            <Button variant="ghost"
              key={p.id}
              type="button"
              data-testid={`mock-persona-${p.id}`}
              title={`${p.email} · ${p.description}`}
              disabled={pending !== null}
              onClick={() => signIn(p)}
              className={cn(
                "flex h-8 min-w-0 items-center justify-between gap-1.5 rounded-md border border-border-2 bg-button px-2 text-left text-micro text-foreground transition-colors hover:bg-button-hover disabled:opacity-50",
                pending === p.id && "bg-button-hover",
              )}
            >
              <span className="truncate">{p.label}</span>
              <span className="shrink-0 font-mono text-[10px] text-muted-foreground-2">{p.provider}</span>
            </Button>
          ))}
        </div>
      )}
      <p
        role="alert"
        className={cn("min-h-[1lh] text-micro text-destructive", !error && "opacity-0 select-none")}
      >
        {error || " "}
      </p>
    </section>
  );
}
