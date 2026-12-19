import * as React from "react";
import { usePlatform, type PlatformDesktopConnection } from "@galaxia/core";
import { toast } from "@galaxia/ui";

/**
 * Desktop sign-in asks once before adding this computer (TON-146 R3, TON-143 `enrollPending`).
 * Shown as one quiet toast: "Add this Mac?" with Add this Mac / Not now. Not now calls
 * `declineEnroll`, so it is never asked again (Add a device still offers it).
 */
export function shouldAskToAddComputer(
  conn: Pick<PlatformDesktopConnection, "mode" | "signedIn" | "enrollPending"> | null | undefined,
): boolean {
  return Boolean(conn && conn.mode === "remote" && conn.signedIn && conn.enrollPending);
}

export function AddThisComputerPromptHost(): null {
  const platform = usePlatform();
  const desktopAuth = platform.desktopAuth;
  const shown = React.useRef(false);
  const isMac = platform.os === "macos";

  React.useEffect(() => {
    if (!platform.isDesktop || !desktopAuth) return;
    let alive = true;
    const check = async () => {
      if (shown.current) return;
      let conn: PlatformDesktopConnection | null = null;
      try {
        conn = await desktopAuth.getConnection();
      } catch {
        return;
      }
      if (!alive || !shouldAskToAddComputer(conn) || shown.current) return;
      shown.current = true;
      const computer = isMac ? "this Mac" : "this computer";
      toast(isMac ? "Add this Mac?" : "Add this computer?", {
        id: "add-this-computer",
        description: "Threads can then run here, with its files and tools. Personal to you.",
        duration: Number.POSITIVE_INFINITY,
        action: {
          label: isMac ? "Add this Mac" : "Add this computer",
          onClick: () => {
            void desktopAuth.enrollRelay().then(
              (res) => {
                if (res.ok) toast.success(`Added ${computer}`);
                else toast.error(res.error || `Couldn't add ${computer}`);
              },
              (err: unknown) =>
                toast.error(err instanceof Error ? err.message : `Couldn't add ${computer}`),
            );
          },
        },
        cancel: {
          label: "Not now",
          onClick: () => {
            void desktopAuth.declineEnroll?.();
          },
        },
      });
    };
    void check();
    // Sign-in completes after the shell mounts: look again when the window regains focus.
    const onFocus = () => void check();
    window.addEventListener("focus", onFocus);
    return () => {
      alive = false;
      window.removeEventListener("focus", onFocus);
    };
  }, [platform.isDesktop, desktopAuth, isMac]);

  return null;
}
