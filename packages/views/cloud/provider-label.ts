/** A sandbox provider's display name, as the server names it (`ProviderLabel` in server/internal/sandbox). */
export function providerLabel(id: string | undefined): string {
  switch (id) {
    case "e2b":
      return "E2B";
    case "open":
      return "Custom provider";
    case "fake":
      return "Local test sandbox";
    case "":
    case undefined:
      return "Cloud";
    default:
      return capitalize(id);
  }
}

export function capitalize(s: string): string {
  return s ? s.charAt(0).toUpperCase() + s.slice(1) : s;
}
