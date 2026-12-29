/** The names of the ways to sign in, in a fixed order. */
const METHODS: readonly { id: string; label: string }[] = [
  { id: "email", label: "Email code" },
  { id: "password", label: "Password" },
  { id: "github", label: "GitHub" },
  { id: "google", label: "Google" },
  { id: "sso", label: "Single sign-on" },
];

/** With which of them somebody can sign in; one that this version doesn't know keeps the name the server uses. */
export function signInMethods(identities: readonly string[]): { id: string; label: string }[] {
  const has = new Set(identities.map((id) => id.replace(/^mock_/, ""))); // developer sign-in
  const known = METHODS.filter((method) => has.has(method.id));
  const rest = [...has].filter((id) => !METHODS.some((method) => method.id === id)).sort();
  return [...known, ...rest.map((id) => ({ id, label: id }))];
}
