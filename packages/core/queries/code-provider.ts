import type { IntegrationStatus } from "../protocol/integrations";
import type { ServerCodeProvider } from "../protocol/providers";
import { useIntegrations } from "./integrations";
import { useBootstrap } from "./providers";

export interface CodeProvider extends ServerCodeProvider {
  /** Whether this person is connected; missing until it is known. */
  status?: IntegrationStatus;
  account?: string;
}

const GITHUB: ServerCodeProvider = { id: "github", name: "GitHub", connect: { label: "Connect GitHub", page: "/settings/account/integrations/github" } };

/**
 * The one place that this server takes repositories from (TON-534). null = only folders on a computer. `failed`: the server
 * didn't say, so nothing is known, and nothing is guessed.
 */
export function useCodeProvider(): { loading: boolean; failed: boolean; retry: () => void; provider: CodeProvider | null } {
  const bootstrap = useBootstrap();
  const integrations = useIntegrations({ retry: false });
  const known = { loading: false, failed: false, retry: () => void bootstrap.refetch() };
  if (!bootstrap.data) return { ...known, loading: !bootstrap.isError, failed: bootstrap.isError, provider: null };
  // A server from before the field has GitHub.
  const provider = bootstrap.data.codeProvider === undefined ? GITHUB : bootstrap.data.codeProvider;
  if (!provider) return { ...known, provider: null };
  const row = integrations.data?.find((i) => i.id === provider.id);
  return { ...known, provider: { ...provider, status: row?.status, account: row?.summary } };
}
