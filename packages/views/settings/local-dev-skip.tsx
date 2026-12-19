import * as React from "react";
import { usePlatform } from "@ton618/core";
import {
  Button, toast } from "@ton618/ui";

/** Whether url points at this computer (loopback), where the local owner secret applies. */
export function isLoopbackUrl(url: string | undefined): boolean {
  if (!url) return false;
  try {
    const host = new URL(url).hostname.replace(/^\[|\]$/g, "").toLowerCase();
    return host === "localhost" || host === "::1" || /^127\.\d+\.\d+\.\d+$/.test(host);
  } catch {
    return false;
  }
}

/**
 * Desktop local dev: skip sign-in when the app's "remote" server is really on this computer (a
 * jwt dev server on 127.0.0.1). Skipping switches the app to local mode, the same as Settings >
 * Connection mode > Local: it talks to the local server as the local owner, with no code and no
 * account. Renders nothing on the web build, for a real remote server, or outside remote mode.
 */
export function LocalDevSkip(): React.JSX.Element | null {
  const platform = usePlatform();
  const desktopAuth = platform.desktopAuth;
  const [show, setShow] = React.useState(false);
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (!platform.isDesktop || !desktopAuth) return;
    let alive = true;
    void desktopAuth
      .getConnection()
      .then((conn) => {
        if (!alive) return;
        setShow(conn.mode === "remote" && isLoopbackUrl(conn.remoteUrl));
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [platform.isDesktop, desktopAuth]);

  if (!show || !desktopAuth) return null;

  const skip = async () => {
    setBusy(true);
    try {
      await desktopAuth.setConnection({ mode: "local" });
      window.location.assign("/");
    } catch (err) {
      setBusy(false);
      toast.error(err instanceof Error ? err.message : "Couldn't switch to local mode");
    }
  };

  return (
    <Button variant="ghost"
      type="button"
      data-testid="local-dev-skip"
      disabled={busy}
      onClick={() => void skip()}
      className="self-start cursor-pointer text-micro text-muted-foreground-2 underline-offset-4 transition-colors hover:text-foreground hover:underline disabled:cursor-default disabled:opacity-50"
    >
      {busy ? "Switching to local mode…" : "Skip sign-in · use local mode"}
    </Button>
  );
}
