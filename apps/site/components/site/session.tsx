"use client"

import * as React from "react"

/**
 * Whether this browser already has a ton618 session on this origin. Asks the server the same
 * question the app's AuthGate does (GET /api/auth/me with the session or local-owner cookie):
 * 200 means the app would open, 401 means it would show /signin. Anything else (no server in
 * front of a static preview, network error) counts as signed out.
 */
export type SessionState = "unknown" | "signed-in" | "signed-out"

const SessionContext = React.createContext<SessionState>("unknown")

let cached: Promise<SessionState> | null = null

function fetchSession(): Promise<SessionState> {
  cached ??= fetch("/api/auth/me", {
    credentials: "same-origin",
    headers: { Accept: "application/json" },
    cache: "no-store",
  })
    .then((res) => (res.ok ? "signed-in" : "signed-out") as SessionState)
    .catch(() => "signed-out" as SessionState)
  return cached
}

export function SessionProvider({ children }: { children: React.ReactNode }) {
  const [state, setState] = React.useState<SessionState>("unknown")

  React.useEffect(() => {
    let alive = true
    void fetchSession().then((s) => {
      if (alive) setState(s)
    })
    return () => {
      alive = false
    }
  }, [])

  return <SessionContext.Provider value={state}>{children}</SessionContext.Provider>
}

/** The answer of the check that runs, for a click that comes before it. After `ms` it counts as signed out. */
export function sessionWithin(ms: number): Promise<SessionState> {
  return Promise.race([fetchSession(), new Promise<SessionState>((done) => setTimeout(() => done("signed-out"), ms))])
}

export function useSession(): SessionState {
  return React.useContext(SessionContext)
}
