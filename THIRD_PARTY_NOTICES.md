# Third-Party Notices

This repository bundles or references the following third-party open-source
assets, each governed by its respective license:

## Bundled Fonts

- **Inter** — Copyright 2020 The Inter Project Authors
  License: SIL Open Font License 1.1 (`packages/ui/assets/fonts/InterVariable*.woff2`)
- **Geist Mono** — Copyright 2023 Vercel, Inc.
  License: SIL Open Font License 1.1 (`packages/ui/assets/fonts/GeistMono-Variable.woff2`)
- **JetBrains Mono Nerd Font** — Copyright 2020 JetBrains s.r.o. / Nerd Fonts
  License: SIL Open Font License 1.1 (`packages/ui/assets/fonts/JetBrainsMonoNerdFontMono-Regular.woff2`)

## Brand Icons

- **`@lobehub/icons-static-svg`** — Copyright (c) 2023 LobeHub
  License: MIT (`https://github.com/lobehub/lobe-icons`)
  SVG path data in `packages/ui/icons/logos.tsx` is inlined from this package.
- **Lark / Feishu mark** — the official three-color bird (`LarkLogo` in `packages/ui/icons/logos.tsx`),
  copied from the logo the Lark desktop client ships. Trademark of Beijing Feishu Technology Co., Ltd.;
  used only to identify the Lark / Feishu integration.
- **Magpie app icon** — Copyright (c) yetone, from the Magpie repository README
  (`https://github.com/yetone/magpie`, `site/public/img/icon-256.png`), License: MIT.
  Downscaled to 128 px and inlined as `MagpieAppIcon` in `packages/ui/icons/magpie-app-icon.tsx`;
  used only to identify Magpie in the setup card and guide.

## File-Type Icons

- **Material Icon Theme** — Copyright (c) 2025 Material Extensions
  License: MIT (`https://github.com/material-extensions/vscode-material-icon-theme`)
  SVG path data in `packages/ui/icons/file-type-icons.tsx` is copied from the `icons/*.svg`
  files of version 5.41.0 (each glyph notes its source file) and recolored with our own tints.

## Bundled Sandbox Runtime

- **E2B Runtime (`e2b-dev/runtime`)** — Copyright E2B (`https://e2b.dev`)
  License: Apache License 2.0 (`sandbox/e2b-runtime/LICENSE`)
  Upstream: `https://github.com/e2b-dev/runtime` (vendored at commit
  `e9cad2a89a40a0c6d3316c32f9813129ca22eda1`, 2026-12-20; see
  `sandbox/e2b-runtime/UPSTREAM.md`).
  Includes E2B Embed (`embed/`), API, Firecracker orchestrator, client-proxy,
  `envd`, Firecracker configs, and OpenAPI/protobuf specs under
  `sandbox/e2b-runtime/`. Our Docker-fallback template patch
  (`sandbox/templates/ubuntu-24-04/envd-docker.patch`) modifies `packages/envd`
  at build time under the same Apache-2.0 license.

## Design Inspiration

General workspace interaction patterns (such as collapsible sidebars, floating
update notifications, and multi-agent workbench ergonomics) draw high-level UX
inspiration from modern developer tools, including shadcn/ui (MIT), Base UI (MIT),
and Multica (`https://github.com/multica-ai/multica`). No proprietary or
copyleft third-party source code is included in this repository.
