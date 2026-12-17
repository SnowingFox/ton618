# Releasing

The desktop app, the `ton` CLI and `ton618-server` normally ship in lockstep (see
[CHANGELOG.md](../CHANGELOG.md)). The CLI can also ship on its own, as `ton` CLI 0.2.2 did.

## The `ton` CLI on npm

`apps/cli` is published as [`@ton618io/cli`](https://www.npmjs.com/package/@ton618io/cli) from the npm
org `ton618io`; the bin is `ton`. tsup bundles `@ton618/core` into `dist/cli.js`, so core is only a
devDependency; the runtime dependencies are `@clack/*`, `cac` and `picocolors`. The workspace
filter is the package name: `bun --filter @ton618io/cli <script>` (`bun run build:cli`,
`bun run dev:cli`).

npm never accepts the same version twice, even after an unpublish, so every publish needs a new
`version` in `apps/cli/package.json`. `ton --version`, `ton update` and the generated CLI reference
all read it.

1. Bump `version` in `apps/cli/package.json`, run `bun install` (it updates `bun.lock`), add a
   CHANGELOG entry, and regenerate the CLI reference: `cd apps/docs && bun run gen:cli`.
2. From a clean checkout of the release commit:

   ```bash
   bun install
   bun run build:cli
   cd apps/cli
   npm pack --dry-run   # expect 4 files: LICENSE, README.md, dist/cli.js, package.json
   ```

3. Smoke-test the tarball under plain Node (no Bun on `PATH`):

   ```bash
   tmp="$(mktemp -d)"
   npm pack --pack-destination "$tmp"                       # still in apps/cli
   npm i -g --prefix "$tmp/prefix" "$tmp"/ton618io-cli-*.tgz
   "$tmp/prefix/bin/ton" --version                          # the new version
   "$tmp/prefix/bin/ton" --help                             # every command group
   ```

4. Publish. The account has 2FA, so pass the current code from the authenticator:

   ```bash
   npm whoami                                       # an owner of the ton618io org
   npm publish --access public --otp=<6-digit code>
   npm view @ton618io/cli version                   # the new version
   npm i -g @ton618io/cli@<version> && ton --version
   ```

`npm publish` runs from `apps/cli` and uses whatever `dist/` is there, so always build right
before publishing. There is no `prepublishOnly` hook: the build needs the Bun workspace, which a
plain `npm publish` would not set up.

## Release notes install block

Start each GitHub release's notes with this, updating the versions and file names:

````md
## Install

**macOS 13+** (Apple silicon: `mac-arm64`, Intel: `mac-x64`). Open the `.dmg` and drag **TON 618** to Applications.

macOS builds are **not notarized** yet (no Developer ID signature). The first time, right-click **TON 618** in Applications and choose **Open**, or run:

```sh
xattr -dr com.apple.quarantine "/Applications/TON 618.app"
```

**Linux** (x64 and arm64): `.AppImage` (`chmod +x` it and run it) or `.deb` (`sudo apt install ./ton618-desktop-<version>-linux-amd64.deb`).

**Windows:** not published yet. Use the web app at https://ton618.ai-skills.sh.

**CLI (`ton`)**, Node 20.19+: `npm i -g @ton618io/cli`

Checksums are in `SHA256SUMS.txt`.
````
