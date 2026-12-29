import * as React from "react";
import { CellLink } from "./admin-shared";

/**
 * Where links to executions and machines lead. The same tables stand in Admin and, for the owners and admins of an
 * organization, in Settings (TON-622), where a machine has no page of its own.
 */
const AdminLinksContext = React.createContext<{ runs: string; machines?: string }>({ runs: "/admin/runs", machines: "/admin/machines" });

export const AdminLinksProvider = AdminLinksContext.Provider;

export function useAdminLinks() {
  return React.useContext(AdminLinksContext);
}

/** A machine as a link where it has a page, else as text. */
export function MachineLink({ id, title, className, children }: {
  id: string;
  title?: string;
  className?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  const { machines } = useAdminLinks();
  return machines
    ? <CellLink to={`${machines}/${id}`} title={title} className={className}>{children}</CellLink>
    : <span title={title ?? id} className={className}>{children}</span>;
}

export function RunLink({ id, className, children }: { id: string; className?: string; children: React.ReactNode }): React.JSX.Element {
  return <CellLink to={`${useAdminLinks().runs}/${id}`} className={className}>{children}</CellLink>;
}
