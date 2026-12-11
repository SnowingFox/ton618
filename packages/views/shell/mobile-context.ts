import * as React from "react";

export interface ShellMobileContextValue {
  openMobileSidebar: () => void;
}

export const ShellMobileContext =
  React.createContext<ShellMobileContextValue | null>(null);

export function useShellMobile(): ShellMobileContextValue | null {
  return React.useContext(ShellMobileContext);
}
