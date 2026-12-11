import type * as React from "react";
import { LarkIntegrationPage } from "./lark-integration-page";

/**
 * `/settings/connectors`: the Lark / Feishu integration page (bots connected by QR or by app
 * credentials) with GitHub issue & PR triggers as a secondary section. Kept as its own export so
 * the existing route and settings search entry keep working next to `/settings/integrations/lark`.
 */
export function ConnectorsSettings(): React.JSX.Element {
  return <LarkIntegrationPage />;
}
