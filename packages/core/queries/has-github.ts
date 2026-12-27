import { useBootstrap } from "./providers";

/** Whether this server works with GitHub (TON-534). undefined = not known yet. */
export function useHasGitHub(): boolean | undefined {
  const { data, isPending } = useBootstrap();
  if (isPending) return undefined;
  return data?.codeProvider === undefined || data.codeProvider?.id === "github";
}
