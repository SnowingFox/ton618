/**
 * The right-hand drawer of a listed item (TON-331): a modal sheet portalled over the whole viewport,
 * sidebar included, with a focus trap. Its body is the calm canvas that the white settings cards
 * float on; an optional footer stays pinned under the scrolling cards.
 */
import * as React from "react";
import {
  SettingsCard,
  SideSheet,
  SideSheetBack,
  SideSheetBody,
  SideSheetClose,
  SideSheetHeader,
  cn,
} from "@ton618/ui";
import { useIsPhone } from "../settings/responsive";

export function SettingsDrawer({
  label,
  onClose,
  header,
  footer,
  children,
}: React.PropsWithChildren<{
  /** What the drawer is, for a screen reader. */
  label: string;
  onClose: () => void;
  header: React.ReactNode;
  footer?: React.ReactNode;
}>): React.JSX.Element {
  return (
    <SettingsDrawerFrame label={label} onClose={onClose}>
      {header}
      <SideSheetBody className="flex flex-col gap-5 bg-bg px-4 pt-4 pb-6 text-caption">{children}</SideSheetBody>
      {footer}
    </SettingsDrawerFrame>
  );
}

/** The drawer without a header or body, for content that brings its own. */
export function SettingsDrawerFrame({ label, onClose, children }: React.PropsWithChildren<{ label: string; onClose: () => void }>): React.JSX.Element {
  const phone = useIsPhone();
  return (
    <SideSheet
      modal
      label={label}
      onClose={onClose}
      presentation={phone ? "fullscreen" : "overlay"}
      className={phone ? undefined : "w-[min(440px,calc(100%-48px))]"}
    >
      {children}
    </SideSheet>
  );
}

/** The item's badge, its name and one line under it. */
export function SettingsDrawerHeader({
  badge,
  title,
  children,
}: React.PropsWithChildren<{ badge?: React.ReactNode; title: string }>): React.JSX.Element {
  return (
    <SideSheetHeader className="min-h-14 items-center gap-2.5 px-4 py-2.5">
      <SideSheetBack />
      {badge}
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">{title}</span>
        {children}
      </span>
      <SideSheetClose />
    </SideSheetHeader>
  );
}

/** The drawer's pinned bar with its actions. */
export function SettingsDrawerFooter({ children, slot }: React.PropsWithChildren<{ slot: string }>): React.JSX.Element {
  return (
    <div
      data-slot={slot}
      className="flex shrink-0 items-center justify-end gap-2 border-t-[0.5px] border-border-1 bg-panel px-4 py-3 max-sm:pb-[calc(env(safe-area-inset-bottom)+0.75rem)]"
    >
      {children}
    </div>
  );
}

/** A quiet 12px label above a card, like Settings v2. */
export function SettingsGroup({
  label,
  children,
  className,
}: React.PropsWithChildren<{ label: string; className?: string }>): React.JSX.Element {
  return (
    <section aria-label={label} className={cn("flex flex-col gap-2", className)}>
      <h3 className="px-0.5 text-caption font-medium text-muted-foreground-2">{label}</h3>
      <SettingsCard>{children}</SettingsCard>
    </section>
  );
}

/** One label/value line inside a card: 12px muted label left, 13px value right. */
export function FactRow({
  label,
  children,
  className,
}: React.PropsWithChildren<{ label: React.ReactNode; className?: string }>): React.JSX.Element {
  return (
    <div className={cn("flex min-h-10 items-center justify-between gap-4 px-4 py-2", className)}>
      <span className="shrink-0 text-caption text-muted-foreground-2">{label}</span>
      <span className="flex min-w-0 items-center justify-end gap-2 text-right text-label text-foreground">
        {children}
      </span>
    </div>
  );
}
