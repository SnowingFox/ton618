import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, type PlatformAdapter } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import type { ComposerAttachmentItem } from "./attachments";
import { CircularProgressRing, ComposerAttachmentStrip } from "./composer-attachments";
import { ComposerCard } from "./composer-card";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

describe("CircularProgressRing", () => {
  test("renders subtle track + indeterminate spinning arc at 0%", () => {
    const html = renderToStaticMarkup(
      <CircularProgressRing progress={0} label="Uploading 0%" slot="test-ring" />,
    );
    expect(html).toContain('data-slot="test-ring"');
    expect(html).toContain('role="progressbar"');
    expect(html).toContain('aria-valuenow="0"');
    expect(html).toContain("<svg");
    expect(html).toContain("animate-[spin");
  });

  test("renders determinate clockwise stroke arc when progress > 0", () => {
    const html = renderToStaticMarkup(
      <CircularProgressRing progress={0.64} label="Uploading 64%" slot="test-ring" />,
    );
    expect(html).toContain('aria-valuenow="64"');
    expect(html).toContain("rotate(-90");
    expect(html).not.toContain("animate-[spin");
  });
});

describe("ComposerAttachmentStrip (Capy-style redesign)", () => {
  test("renders Capy-style large file card while uploading at 0% and 64% with middle truncation and quiet inline remove", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "dmg-0",
        kind: "file",
        name: "Aside-2.0.14-universal-arm64.dmg",
        mimeType: "application/x-apple-diskimage",
        size: 98 * 1024 * 1024,
        status: "processing",
        progress: 0,
        stage: "uploading",
      },
      {
        id: "dmg-64",
        kind: "file",
        name: "Aside-2.0.14-universal-arm64.dmg",
        mimeType: "application/x-apple-diskimage",
        size: 98 * 1024 * 1024,
        status: "processing",
        progress: 0.64,
        stage: "uploading",
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
      />,
    );
    expect(html).toContain('data-slot="composer-file-card"');
    expect(html).toContain('data-status="processing"');
    expect(html).toContain("border-[0.5px]");
    expect(html).toContain("border-border-2");
    expect(html).toContain("bg-card");
    expect(html).toContain("shadow-none");
    // Middle-truncated filename preserving prefix + extension, full name in title
    expect(html).toContain("Aside-2.0.…-arm64.dmg");
    expect(html).toContain('title="Aside-2.0.14-universal-arm64.dmg"');
    // Uploading NN% captions and SVG circular progress rings
    expect(html).toContain("Uploading 0%");
    expect(html).toContain("Uploading 64%");
    expect(html).toContain('role="progressbar"');
    expect(html).toContain('aria-valuenow="0"');
    expect(html).toContain('aria-valuenow="64"');
    expect(html).toContain("<circle");
    // Quiet inline remove button, NO protruding black floating badge
    expect(html).toContain('aria-label="Remove Aside-2.0.14-universal-arm64.dmg"');
    expect(html).not.toContain("-top-1.5 -right-1.5");
    expect(html).not.toContain("bg-foreground text-background");
  });

  test("renders ready file card with crisp icon, formatted size & file type, and no progress ring", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "pdf-1",
        kind: "file",
        name: "quarterly-architecture-review-2026.pdf",
        mimeType: "application/pdf",
        size: Math.round(2.4 * 1024 * 1024),
        blobId: "att-blob-pdf",
        status: "ready",
        progress: 1,
        stage: "ready",
      },
      {
        id: "dmg-ready",
        kind: "file",
        name: "Aside-2.0.14-universal-arm64.dmg",
        mimeType: "application/x-apple-diskimage",
        size: 153 * 1024 * 1024,
        blobId: "att-blob-dmg",
        status: "ready",
        progress: 1,
        stage: "ready",
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
      />,
    );
    expect(html).toContain('data-status="ready"');
    expect(html).toContain("2.4 MB · PDF");
    expect(html).toContain("153 MB · DMG");
    expect(html).toContain("Aside-2.0.…-arm64.dmg");
    expect(html).not.toContain('role="progressbar"');
  });

  test("renders calm restrained image tile with centered circular ring while uploading (no dark scrim or white pill bar)", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "img-1",
        kind: "image",
        name: "retina-shot.png",
        mimeType: "image/png",
        size: 4_500_000,
        previewUrl: "blob:optimistic-1",
        status: "processing",
        progress: 0.45,
        stage: "uploading",
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
      />,
    );
    expect(html).toContain('data-slot="composer-image-thumb"');
    expect(html).toContain('data-status="processing"');
    expect(html).toContain('src="blob:optimistic-1"');
    expect(html).toContain('data-slot="composer-attachment-progress"');
    expect(html).toContain('role="progressbar"');
    expect(html).toContain('aria-valuenow="45"');
    expect(html).toContain('aria-label="Remove retina-shot.png"');
    // Inset corner × button, no dark scrim, no pill bar, no protruding black circle
    expect(html).toContain("top-1 right-1");
    expect(html).not.toContain("from-black/50");
    expect(html).not.toContain("bg-white/30");
    expect(html).not.toContain("-top-1.5 -right-1.5");
  });

  test("renders concise error state with inline Retry and remove controls for file cards and image tiles", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "err-img",
        kind: "image",
        name: "broken.png",
        mimeType: "image/png",
        previewUrl: "blob:broken",
        status: "error",
        progress: 0,
        error: "Upload failed — check your connection.",
      },
      {
        id: "err-file",
        kind: "file",
        name: "Aside-2.0.14-universal-arm64.dmg",
        mimeType: "application/x-apple-diskimage",
        status: "error",
        progress: 0,
        error: "Upload failed — check your connection.",
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
      />,
    );
    expect(html).toContain('data-status="error"');
    expect(html).toContain('data-slot="composer-attachment-retry"');
    expect(html).toContain('aria-label="Retry broken.png"');
    expect(html).toContain('aria-label="Remove broken.png"');
    expect(html).toContain('aria-label="Retry Aside-2.0.14-universal-arm64.dmg"');
    expect(html).toContain('aria-label="Remove Aside-2.0.14-universal-arm64.dmg"');
    expect(html).toContain("Network error");
    expect(html).toContain(">Retry</button>");
  });

  test("supports side-chat slotPrefix with identical Capy-style cards and image tiles", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "side-1",
        kind: "image",
        name: "btw.png",
        mimeType: "image/png",
        previewUrl: "blob:side-1",
        status: "processing",
        progress: 0.72,
        stage: "uploading",
      },
      {
        id: "side-2",
        kind: "file",
        name: "Aside-2.0.14-universal-arm64.dmg",
        mimeType: "application/x-apple-diskimage",
        size: 64 * 1024 * 1024,
        status: "processing",
        progress: 0.48,
        stage: "uploading",
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
        slotPrefix="side-chat"
      />,
    );
    expect(html).toContain('data-slot="side-chat-attachments"');
    expect(html).toContain('data-slot="side-chat-image-thumb"');
    expect(html).toContain('data-slot="side-chat-file-card"');
    expect(html).toContain('data-slot="side-chat-attachment-progress"');
    expect(html).toContain('aria-valuenow="72"');
    expect(html).toContain('aria-valuenow="48"');
    expect(html).toContain("Uploading 48%");
  });
});

describe("ComposerCard flat border styling", () => {
  test("renders flat hairline border without heavy drop shadow classes", () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <WebNavigationProvider>
          <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
            <TooltipProvider>
              <ComposerCard
                value=""
                onChange={() => undefined}
                onSubmit={() => undefined}
                harness="claude-code"
                onHarnessChange={() => undefined}
                modelKey="claude-sonnet-4-5"
                routeId="default"
                onSelectModel={() => undefined}
                effort="high"
                onEffortChange={() => undefined}
                fastMode={false}
                onFastModeChange={() => undefined}
                planMode={false}
                onPlanModeChange={() => undefined}
                attachments={[]}
                onAddAttachment={() => undefined}
                onRemoveAttachment={() => undefined}
              />
            </TooltipProvider>
          </CoreProvider>
        </WebNavigationProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('data-slot="composer-card"');
    expect(html).toContain("border-[0.5px]");
    expect(html).toContain("border-border-2");
    expect(html).toContain("focus-within:border-border-3");
    expect(html).toContain("shadow-none");
    expect(html).not.toContain("--sh-composer");
    expect(html).not.toContain("0_2px_10px");
  });
});
