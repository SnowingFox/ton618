import * as React from "react";
import type { Thread, TurnRecord } from "@ton618/core";
import { machineFailureCopy } from "../machines/machine-model";
import {
  BypassPermissionNotice,
  isBypassPermissionError,
} from "./bypass-permission-notice";
import { CloudStartFailedLine, isCloudStartFailure } from "./cloud-transcript-lines";
import {
  LlmErrorNotice,
  formatGenericErrorTitle,
  isLlmGatewayError,
} from "./llm-error-notice";
import { MachineFailureNotice } from "./machine-turn-status";
import { RouteErrorNotice, isRouteError } from "./route-error-notice";
import { SetupEnvironmentLine, SetupErrorLine } from "./setup-environment-block";
import type { SetupEnvironmentView } from "./setup-environment-model";

/**
 * A turn's error, restrained (TON-188, owner rule 2026-12-14): a small muted error dot, the title
 * in the normal foreground and the message muted below it; no card, no red text. Long messages
 * wrap (they are often the only clue), monospace only when they look like a path or command.
 */
export function TurnErrorLine({
  title,
  message,
}: {
  title: string;
  message?: string;
}): React.JSX.Element {
  const text = message?.trim();
  return (
    <div
      data-slot="error-block"
      role="status"
      className="flex min-w-0 flex-col gap-0.5 text-[13px] leading-[18px]"
    >
      <span className="flex min-w-0 items-center gap-1.5">
        <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-destructive/60" />
        <span className="font-medium text-foreground/85">{title}</span>
      </span>
      {text && (
        <span className="min-w-0 pl-3 whitespace-pre-wrap break-words text-muted-foreground-2">
          {text}
        </span>
      )}
    </div>
  );
}

/** A turn that never started because its repository couldn't be checked out: one line in the
 * error tone; the current one carries the fix (TON-88). */
function CheckoutFailedLine({
  message,
  setupView,
  setupThread,
}: {
  message?: string;
  setupView?: SetupEnvironmentView | null;
  setupThread?: Pick<Thread, "id" | "projectId" | "targetId" | "title">;
}): React.JSX.Element {
  if (setupView?.phase === "error") {
    return <SetupEnvironmentLine view={setupView} thread={setupThread} />;
  }
  return (
    <div data-slot="checkout-failed">
      <SetupErrorLine message={message || "Couldn't check out the repository"} />
    </div>
  );
}

export function TurnErrorBlock({
  code,
  message,
  modelKey,
  targetId,
  cwd,
  isCloud,
  setupFailedLive,
  setupView,
  setupThread,
}: {
  code?: string;
  message: string;
  modelKey?: string;
  targetId?: string;
  cwd?: string;
  isCloud: boolean;
  setupFailedLive: boolean;
  setupView?: SetupEnvironmentView | null;
  setupThread?: Pick<Thread, "id" | "projectId" | "targetId" | "title">;
}): React.JSX.Element | null {
  if (code === "checkout_failed") {
    return setupFailedLive ? null : (
      <CheckoutFailedLine
        message={message}
        setupView={setupView}
        setupThread={setupThread}
      />
    );
  }
  if (isBypassPermissionError(code, message)) {
    return (
      <BypassPermissionNotice
        targetId={targetId}
        cwd={cwd}
        message={message}
        isCloud={isCloud}
      />
    );
  }
  if (isRouteError(code)) {
    return <RouteErrorNotice code={code} message={message} model={modelKey} />;
  }
  if (machineFailureCopy(code)) {
    return <MachineFailureNotice code={code} message={message} />;
  }
  if (isLlmGatewayError(code, message)) {
    return <LlmErrorNotice code={code} message={message} model={modelKey} />;
  }
  return <TurnErrorLine title={formatGenericErrorTitle(code)} message={message} />;
}

export function TurnFailedFallback({
  turn,
  targetId,
  cwd,
  isCloud,
  setupFailedLive,
  setupView,
  setupThread,
}: {
  turn: TurnRecord;
  targetId?: string;
  cwd?: string;
  isCloud: boolean;
  setupFailedLive: boolean;
  setupView?: SetupEnvironmentView | null;
  setupThread?: Pick<Thread, "id" | "projectId" | "targetId" | "title">;
}): React.JSX.Element | null {
  if (
    turn.errorCode === "checkout_failed" ||
    (turn.errorCode === "harness_missing" && setupView?.phase === "error")
  ) {
    return setupFailedLive ? null : (
      <CheckoutFailedLine
        message={turn.errorMessage}
        setupView={setupView}
        setupThread={setupThread}
      />
    );
  }
  if (isBypassPermissionError(turn.errorCode, turn.errorMessage)) {
    return (
      <BypassPermissionNotice
        targetId={targetId}
        cwd={cwd}
        message={turn.errorMessage}
        isCloud={isCloud}
      />
    );
  }
  if (isRouteError(turn.errorCode)) {
    return (
      <RouteErrorNotice
        code={turn.errorCode}
        message={turn.errorMessage}
        model={turn.modelKey}
      />
    );
  }
  if (
    isCloudStartFailure(turn.errorCode) &&
    (isCloud || Boolean(turn.sandboxRequestId) || Boolean(turn.sandboxStatus))
  ) {
    return (
      <CloudStartFailedLine
        code={turn.errorCode}
        message={turn.errorMessage}
        requestId={turn.sandboxRequestId ?? turn.sandboxStatus?.requestId}
      />
    );
  }
  if (machineFailureCopy(turn.errorCode)) {
    return <MachineFailureNotice code={turn.errorCode} message={turn.errorMessage} />;
  }
  if (isLlmGatewayError(turn.errorCode, turn.errorMessage)) {
    return (
      <LlmErrorNotice
        code={turn.errorCode}
        message={turn.errorMessage}
        model={turn.modelKey}
      />
    );
  }
  if (!turn.errorMessage) return null;
  return (
    <TurnErrorLine
      title={formatGenericErrorTitle(turn.errorCode)}
      message={turn.errorMessage}
    />
  );
}
