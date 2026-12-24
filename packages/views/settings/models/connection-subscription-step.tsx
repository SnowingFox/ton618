import * as React from "react";
import { ArrowLeft, Check, Copy, Unplug, X } from "lucide-react";
import {
  Button,
  DotGridLoader,
  Pressable,
  ProviderLogo,
  SheetTitle,
  cn,
} from "@ton618/ui";
import { QuotaWindows } from "../quota-windows";
import { describeSubscription, type SubscriptionView } from "./model-catalog";
import type { ProviderPreset } from "./provider-presets";
import { Disclosure, OtherWayRow } from "./disclosure";
import { PRIMARY_BUTTON } from "./web-sign-in";
import { ComputerSignIn } from "./computer-sign-in";
import { ConnectionStatusPill } from "./connection-status-pill";

export interface ConnectionSubscriptionStepProps {
  selectedPreset: ProviderPreset;
  isDesktop: boolean;
  signInPending: boolean;
  onSignInPendingChange: (pending: boolean) => void;
  activeSubKey: string;
  activeSubView: SubscriptionView | undefined;
  activeSubConnected: boolean;
  activeSubFound: boolean;
  activeSubDisconnected: boolean;
  subChecked: boolean;
  subChecking: boolean;
  subDisconnecting: boolean;
  subReconnecting: boolean;
  copiedCmd: boolean;
  onBack: () => void;
  onClose: () => void;
  onCheckSubscription: () => void;
  onDisconnectSubscription: (key: string, label: string) => void;
  onReconnectSubscription: (key: string, label: string) => void;
  onSwitchToApiKey: () => void;
  onCopyCli: (cmd: string) => void;
}

export function ConnectionSubscriptionStep({
  selectedPreset,
  isDesktop,
  signInPending,
  activeSubKey,
  activeSubView,
  activeSubConnected,
  activeSubFound,
  activeSubDisconnected,
  subChecked,
  subChecking,
  subDisconnecting,
  subReconnecting,
  copiedCmd,
  onBack,
  onClose,
  onCheckSubscription,
  onDisconnectSubscription,
  onReconnectSubscription,
  onSwitchToApiKey,
  onCopyCli,
}: ConnectionSubscriptionStepProps): React.JSX.Element {
  if (selectedPreset.id === "codex" || selectedPreset.id === "grok") {
    return (
      <ComputerSignIn provider={selectedPreset.id === "codex" ? "chatgpt" : "grok"} onClose={onClose} onBack={onBack}>
        {selectedPreset.id === "codex" && (activeSubConnected || activeSubFound || activeSubDisconnected) && (
          <div className="flex items-center justify-between gap-2 text-[12px] text-muted-foreground-2">
            <span>Codex CLI · {activeSubConnected ? "Connected" : "Found"}</span>
            <Button size="sm" variant="ghost" disabled={subReconnecting || subDisconnecting} onClick={() => {
              const update = activeSubConnected ? onDisconnectSubscription : onReconnectSubscription;
              update(activeSubKey, "Codex");
            }}>{activeSubConnected ? "Disconnect CLI" : "Connect CLI"}</Button>
          </div>
        )}
      </ComputerSignIn>
    );
  }

  /** Paired-device CLI check: "Check connection", or "Refresh status" once a session is found. */
  const renderCliCheckButton = (primary: boolean) => (
    <Button
      type="button"
      disabled={subChecking}
      onClick={onCheckSubscription}
      variant={primary ? "outline" : "soft"}
      size={primary ? "default" : "sm"}
      className={primary ? "h-9 w-fit px-4" : undefined}
    >
      {subChecking && <DotGridLoader size={11} />}
      <span>
        {subChecking
          ? "Checking…"
          : activeSubConnected
            ? "Refresh status"
            : "Check connection"}
      </span>
    </Button>
  );

  const renderCliCheckResult = () =>
    subChecked && !activeSubDisconnected ? (
      <p
        className={cn(
          "text-[12.5px]",
          activeSubConnected
            ? "text-emerald-700 dark:text-emerald-400"
            : "text-muted-foreground-2",
        )}
      >
        {activeSubConnected ? "CLI session found." : "No CLI session found."}
      </p>
    ) : null;

  return (
    <>
      <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border-1 px-6 py-4">
        <div className="flex min-w-0 items-center gap-2.5">
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Back to providers"
            onClick={onBack}
            className="rounded-lg text-muted-foreground-2 hover:text-foreground"
          >
            <ArrowLeft className="size-4" />
          </Button>
          <span className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-secondary/65 text-foreground">
            <ProviderLogo provider={selectedPreset.logo} size={16} mono />
          </span>
          <SheetTitle className="truncate text-[15px] font-semibold tracking-[-0.015em] text-foreground">
            {selectedPreset.name}
          </SheetTitle>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label="Close"
          onClick={onClose}
          className="rounded-lg text-muted-foreground-2 hover:text-foreground"
        >
          <X className="size-4" />
        </Button>
      </div>

      <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto px-6 py-6">
        <div className="flex flex-col gap-3">
          {/* A CLI session found on a paired device: compact row, like a web connection. */}
          {!signInPending &&
            (activeSubConnected || activeSubDisconnected || activeSubFound) && (
              <div className="flex flex-col gap-2">
                <div className="flex items-center gap-3 py-2.5">
                  <span className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-secondary/65 text-foreground">
                    <ProviderLogo provider={selectedPreset.logo} size={16} mono />
                  </span>
                  <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="flex min-w-0 items-center gap-2">
                      <span className="truncate text-[13.5px] font-medium text-foreground">
                        {selectedPreset.name} CLI
                      </span>
                      <ConnectionStatusPill
                        tone={
                          activeSubConnected
                            ? "connected"
                            : activeSubFound
                              ? "found"
                              : "disconnected"
                        }
                        label={
                          activeSubConnected
                            ? "Connected"
                            : activeSubFound
                              ? "Found"
                              : "Off"
                        }
                      />
                    </span>
                    <span className="truncate text-[12.5px] text-muted-foreground-2">
                      {(activeSubConnected || activeSubFound) && activeSubView
                        ? activeSubFound
                          ? `Signed in on a device${activeSubView.accountLabel ? ` as ${activeSubView.accountLabel}` : ""}. Connect to use it for your threads.`
                          : describeSubscription(activeSubView)
                        : "Not used until you connect it"}
                    </span>
                  </div>
                  {activeSubDisconnected || activeSubFound ? (
                    <Pressable
                      type="button"
                      disabled={subReconnecting}
                      onClick={() =>
                        onReconnectSubscription(activeSubKey, selectedPreset.name)
                      }
                      className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-2.5 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50"
                    >
                      {subReconnecting ? <DotGridLoader size={11} /> : null}
                      <span>Connect</span>
                    </Pressable>
                  ) : (
                    <Pressable
                      type="button"
                      disabled={subDisconnecting}
                      onClick={() =>
                        onDisconnectSubscription(activeSubKey, selectedPreset.name)
                      }
                      className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[12.5px] font-medium text-muted-foreground-2 transition-colors hover:bg-destructive-soft/50 hover:text-destructive disabled:pointer-events-none disabled:opacity-50"
                    >
                      {subDisconnecting ? (
                        <DotGridLoader size={11} />
                      ) : (
                        <Unplug className="size-3.5" />
                      )}
                      <span>Disconnect</span>
                    </Pressable>
                  )}
                </div>
                {activeSubConnected &&
                  activeSubView &&
                  activeSubView.windows.length > 0 && (
                    <div className="rounded-xl bg-secondary/45 px-4 py-3">
                      <QuotaWindows
                        windows={activeSubView.windows}
                        className="justify-start"
                      />
                    </div>
                  )}
              </div>
            )}

          {selectedPreset.id === "claude" ? (
            !activeSubConnected && !activeSubFound && !activeSubDisconnected && (
              <>
                <p className="text-[13px] text-muted-foreground-2">
                  Run <code>claude auth login</code> on your computer, then check the connection here.
                </p>
                {renderCliCheckButton(true)}
                {renderCliCheckResult()}
              </>
            )
          ) : (
            /* CLI-only subscriptions (OpenCode): on desktop the local CLI check is the
               primary; on the web an API key works everywhere, the paired-device check
               moves under "Other ways". */
            <>
              {!activeSubConnected && !activeSubDisconnected && (
                <p className="text-[13px] text-muted-foreground-2">
                  {isDesktop
                    ? `Sign in with the ${selectedPreset.name} CLI on this computer or a devbox.`
                    : `${selectedPreset.name} signs in through its CLI on a paired device. Without one, use an API key.`}
                </p>
              )}
              {!activeSubDisconnected &&
                (isDesktop || activeSubConnected ? (
                  renderCliCheckButton(!activeSubConnected)
                ) : (
                  <Pressable
                    type="button"
                    onClick={onSwitchToApiKey}
                    className={cn(PRIMARY_BUTTON, "w-fit")}
                  >
                    Use API key
                  </Pressable>
                ))}
              {(isDesktop || activeSubConnected) && renderCliCheckResult()}
            </>
          )}
        </div>

        {!signInPending && (
          <Disclosure label="Other ways to connect">
            <div className="flex flex-col divide-y divide-border-1">
              {(selectedPreset.id !== "claude" && !isDesktop && !activeSubConnected) && (
                <OtherWayRow
                  title="CLI on a paired device"
                  detail={
                    isDesktop
                      ? "Use a CLI login on this machine or a devbox."
                      : "Needs TON 618 Desktop or a paired devbox."
                  }
                  action={
                    activeSubDisconnected ? undefined : renderCliCheckButton(false)
                  }
                >
                  {renderCliCheckResult()}
                </OtherWayRow>
              )}
              {selectedPreset.cliLoginCommand && (
                <OtherWayRow title="Sign in from a terminal">
                  <div className="flex items-center justify-between gap-2 rounded-xl bg-secondary/55 py-1.5 pr-1.5 pl-3.5">
                    <div className="flex min-w-0 items-center gap-2 font-mono text-[12.5px]">
                      <span
                        aria-hidden="true"
                        className="select-none text-muted-foreground-3"
                      >
                        $
                      </span>
                      <code className="truncate text-foreground">
                        {selectedPreset.cliLoginCommand}
                      </code>
                    </div>
                    <Pressable
                      type="button"
                      aria-label="Copy login command"
                      onClick={() => onCopyCli(selectedPreset.cliLoginCommand!)}
                      className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                    >
                      {copiedCmd ? (
                        <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                      ) : (
                        <Copy className="size-3.5" />
                      )}
                    </Pressable>
                  </div>
                </OtherWayRow>
              )}
              <OtherWayRow
                title="API key"
                detail="Connect a direct endpoint instead."
                action={
                  <Pressable
                    type="button"
                    onClick={onSwitchToApiKey}
                    className="inline-flex h-7 shrink-0 cursor-pointer items-center rounded-lg bg-secondary/75 px-3 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary"
                  >
                    Use API key
                  </Pressable>
                }
              />
            </div>
          </Disclosure>
        )}
      </div>
    </>
  );
}
