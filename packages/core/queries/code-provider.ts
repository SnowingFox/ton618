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

/** The one place that this server takes repositories from (TON-534). null = only folders on a computer. */
export function useCodeProvider(): { loading: boolean; provider: CodeProvider | null } {
  const bootstrap = useBootstrap();
  const integrations = useIntegrations({ retry: false });
  if (bootstrap.isPending) return { loading: true, provider: null };
  const provider = bootstrap.data?.codeProvider === undefined ? GITHUB : bootstrap.data.codeProvider;
  if (!provider) return { loading: false, provider: null };
  const row = integrations.data?.find((i) => i.id === provider.id);
  return { loading: false, provider: { ...provider, status: row?.status, account: row?.summary } };
}
