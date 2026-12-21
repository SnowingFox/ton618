/** Settings → Integrations → GitHub → Pull requests (TON-348): pure choice/wording model. */

export type PRIdentityChoice = "auto" | "app" | "device";

export const PR_IDENTITY_OPTIONS: ReadonlyArray<{ value: PRIdentityChoice; label: string }> = [
  { value: "auto", label: "Automatic" },
  { value: "app", label: "GitHub App bot" },
  { value: "device", label: "Device git login" },
];

/** The stored workspace value ("" / "app" / "device") as a picker choice. */
export function prIdentityValue(stored: string | undefined | null): PRIdentityChoice {
  return stored === "app" || stored === "device" ? stored : "auto";
}

/** One quiet line under the setting explaining what happens now. */
export function prIdentitySummary(choice: PRIdentityChoice, appCovers: boolean, botName?: string): string {
  const bot = botName ? `the App bot (${botName})` : "the App bot";
  switch (choice) {
    case "app":
      return `Always ${bot}, with short-lived tokens for one repository. Repositories the App doesn't cover can't be pushed by agents.`;
    case "device":
      return "Each computer's own git and gh login. Cloud sandboxes still use the App.";
    default:
      return appCovers
        ? `${bot[0]!.toUpperCase()}${bot.slice(1)} for repositories the App covers; otherwise the computer's own git login.`
        : "The computer's own git login until the App covers a repository, then the App bot.";
  }
}
