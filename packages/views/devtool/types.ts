/** What a shell tells the devtool about itself. */
export interface DevToolPlatform {
  kind: "web" | "desktop";
  /** Build identity, e.g. "vite dev" or the app version. */
  build: string;
  apiBaseUrl: string;
}

/** Where the shell is showing right now (changes on every navigation). */
export interface DevToolPage {
  /** In-app route: path, query and fragment. */
  route: string;
  /** Full address (web: the browser URL). */
  url: string;
  /** Navigate inside the app. */
  navigate: (to: string) => void;
}
