import * as React from "react";
import { QRCode } from "react-qr-code";
import { Check, Copy, ExternalLink, RefreshCw } from "lucide-react";
import {
  Ton618ApiError,
  useBeginLarkRegistration,
  useCancelLarkRegistration,
  useLarkRegistration,
  type ConnectorScope,
  type LarkDomain,
  type LarkRegistrationSession,
} from "@ton618/core";
import { Button, DotGridLoader, DurationRoll, Skeleton, TextShimmer, buttonVariants, cn, copyText } from "@ton618/ui";
import {
  larkQrPhase,
  larkRegionLabel,
  larkScanStatus,
  registrationErrorView,
  remainingMs,
  type LarkQrPhase,
} from "./lark-integration-model";

/** Ticks once a second while `active`. */
export function useNow(active: boolean): number {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [active]);
  return now;
}

export interface LarkQrSetup {
  phase: LarkQrPhase;
  session?: LarkRegistrationSession;
  beginError: Error | null;
  lost: boolean;
  /** Milliseconds left on the code. */
  left: number;
  start: (input: { region: LarkDomain; botId?: string; scope?: ConnectorScope }) => void;
  /** Stop (cancelling a pending session on the server) and go back to idle. */
  stop: () => void;
}

/**
 * One QR (device-flow) setup of a Feishu/Lark bot for a captain: begin, poll every second, and
 * report a single phase (see larkQrPhase). Leaving (unmount) cancels a pending session. Shared
 * by the connect dialog and the captain's Lark pane so both behave the same.
 */
export function useLarkQrSetup(): LarkQrSetup {
  const begin = useBeginLarkRegistration();
  const cancel = useCancelLarkRegistration();
  const [started, setStarted] = React.useState(false);
  const [sessionId, setSessionId] = React.useState<string>();
  const query = useLarkRegistration(sessionId);
  const session = sessionId ? query.data : undefined;
  const lost = query.error instanceof Ton618ApiError && query.error.status === 404;
  const now = useNow(started && session?.status === "pending");
  const phase = larkQrPhase({ started, beginError: begin.error, session, lost, now });

  const pendingRef = React.useRef<string | undefined>(undefined);
  pendingRef.current = session?.status === "pending" ? session.sessionId : undefined;
  const cancelMutate = cancel.mutate;
  React.useEffect(
    () => () => {
      if (pendingRef.current) cancelMutate(pendingRef.current);
    },
    [cancelMutate],
  );

  const beginMutate = begin.mutate;
  const beginReset = begin.reset;
  const start = React.useCallback(
    (input: { region: LarkDomain; botId?: string; scope?: ConnectorScope }) => {
      if (pendingRef.current) cancelMutate(pendingRef.current);
      pendingRef.current = undefined;
      setSessionId(undefined);
      beginReset();
      setStarted(true);
      beginMutate(input, { onSuccess: (s) => setSessionId(s.sessionId), onError: () => undefined });
    },
    [beginMutate, beginReset, cancelMutate],
  );
  const stop = React.useCallback(() => {
    if (pendingRef.current) cancelMutate(pendingRef.current);
    pendingRef.current = undefined;
    setSessionId(undefined);
    beginReset();
    setStarted(false);
  }, [beginReset, cancelMutate]);

  return { phase, session, beginError: begin.error, lost, left: remainingMs(session?.expiresAt, now), start, stop };
}

/** QR code size and its white quiet zone (scanners need ~4 modules of margin). */
const QR_SIZE = 192;
const QR_QUIET = 14;
const QR_FRAME = QR_SIZE + QR_QUIET * 2;

/**
 * The scan step: a centered card with a large QR, one instruction line, a quiet live status
 * ("Waiting for scan…" → "Authorizing…", time left in small text) and "Open in {cloud}". A
 * failure (expired, cancelled in Feishu, any error) keeps the same footprint: the faded code,
 * one line and "Try again".
 */
export function LarkQrScan({
  region,
  setup,
  onRetry,
  className,
}: {
  region: LarkDomain;
  setup: LarkQrSetup;
  onRetry: () => void;
  className?: string;
}): React.JSX.Element {
  const { phase, session, beginError, lost, left } = setup;
  const cloud = larkRegionLabel(session?.region ?? region);
  const failed = phase === "expired" || phase === "denied" || phase === "error";
  const errorView = !failed
    ? undefined
    : beginError
      ? { title: `Couldn't reach ${cloud}`, detail: beginError.message, retryLabel: "Try again" }
      : phase === "expired"
        ? registrationErrorView({ region, reason: "expired" })
        : registrationErrorView(session, lost);
  const qrUrl = session?.qrUrl;
  const waiting = phase === "waiting" && Boolean(qrUrl);
  const status = larkScanStatus(session);

  return (
    <div data-slot="lark-qr-scan" data-phase={phase} className={cn("flex flex-col items-center gap-4", className)}>
      <div
        className="relative grid shrink-0 place-items-center overflow-hidden rounded-[var(--radius-card)] bg-white shadow-card ring-[0.5px] ring-black/10"
        style={{ width: QR_FRAME, height: QR_FRAME }}
      >
        {qrUrl && (waiting || failed) ? (
          <QRCode
            value={qrUrl}
            size={QR_SIZE}
            level="M"
            bgColor="#ffffff"
            fgColor="#0a0a0a"
            title={waiting ? `QR code: scan with ${cloud}` : undefined}
            aria-hidden={waiting ? undefined : true}
            className={cn("transition-[opacity,filter] duration-200", failed && "opacity-[0.12] blur-[1.5px]")}
          />
        ) : failed ? null : (
          <Skeleton className="rounded-md bg-neutral-200/70" style={{ width: QR_SIZE, height: QR_SIZE }} />
        )}
        {failed && (
          <span aria-hidden="true" className="absolute grid size-10 place-items-center rounded-full bg-neutral-900 text-white">
            <RefreshCw className="size-4" />
          </span>
        )}
      </div>

      {/* Two fixed-height lines: instruction (or the failure) and the live status. */}
      <div className="flex w-full flex-col items-center gap-1 text-center">
        <p className={cn("h-5 truncate text-label", failed ? "font-medium text-foreground" : "text-foreground")}>
          {failed ? errorView?.title : `Open ${cloud} on your phone and scan`}
        </p>
        <div className="flex h-4 items-center justify-center gap-1.5 text-caption text-muted-foreground-2">
          {failed ? (
            errorView?.detail ? <span className="max-w-[340px] truncate">{errorView.detail}</span> : null
          ) : waiting && session ? (
            <>
              <span role="status" aria-live="polite" className="flex items-center gap-1.5">
                <DotGridLoader size={10} className="text-muted-foreground-2" />
                <TextShimmer tone="tertiary">{status === "authorizing" ? "Authorizing…" : "Waiting for scan…"}</TextShimmer>
              </span>
              <span aria-hidden="true" className="text-muted-foreground-3">·</span>
              <span className="text-micro text-muted-foreground-3 tabular-nums">
                <DurationRoll ms={Math.max(left, 1000)} align="end" /> left
              </span>
            </>
          ) : (
            <Skeleton className="h-3 w-40 rounded-[3px]" />
          )}
        </div>
      </div>

      <div className="flex h-[var(--button-height-sm)] items-center justify-center">
        {failed ? (
          <Button variant="outline" type="button" size="sm" onClick={onRetry} autoFocus>
            {errorView?.retryLabel ?? "Try again"}
          </Button>
        ) : waiting && qrUrl ? (
          <a href={qrUrl} target="_blank" rel="noreferrer" className={buttonVariants({ variant: "outline", size: "sm" })}>
            <ExternalLink className="size-3.5" />
            Open in {cloud}
          </a>
        ) : (
          <Skeleton className="h-[var(--button-height-sm)] w-32" />
        )}
      </div>
    </div>
  );
}

/** A brief "done" moment: the disc pops in and the tick draws itself (static under reduced motion). */
export function SuccessCheck({ size = 48, className }: { size?: number; className?: string }): React.JSX.Element {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "ton-check-pop grid shrink-0 place-items-center rounded-full bg-emerald-500/12 text-emerald-600 ring-[0.5px] ring-emerald-500/25 dark:text-emerald-400",
        className,
      )}
      style={{ width: size, height: size }}
    >
      <svg viewBox="0 0 24 24" width={size * 0.46} height={size * 0.46} fill="none" stroke="currentColor" strokeWidth={2.4} strokeLinecap="round" strokeLinejoin="round">
        <path className="ton-check-draw" d="M5 12.5l4.5 4.5L19 7.5" />
      </svg>
    </span>
  );
}

export function CopyButton({
  text,
  label,
  copiedLabel = "Copied",
  variant = "ghost",
  className,
}: {
  text: string;
  label: string;
  copiedLabel?: string;
  variant?: "ghost" | "outline";
  className?: string;
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  React.useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(false), 1500);
    return () => clearTimeout(t);
  }, [copied]);
  return (
    <Button
      type="button"
      size="xs"
      variant={variant}
      className={className}
      onClick={() => {
        void copyText(text).then((ok) => ok && setCopied(true));
      }}
    >
      {copied ? <Check className="size-3 text-emerald-600 dark:text-emerald-400" /> : <Copy className="size-3" />}
      <span className="inline-block min-w-[6ch] text-left" aria-live="polite">
        {copied ? copiedLabel : label}
      </span>
    </Button>
  );
}
