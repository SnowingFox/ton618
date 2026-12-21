# ton CLI for the template image

`make sandbox-template-cli` (from the repo root) builds the self-contained `ton` CLI bundle and copies it here as `cli.js` (git-ignored). The Dockerfile then installs it as `/opt/ton618/cli/cli.js` with `/usr/local/bin/ton` pointing to it.

Without `cli.js` here, the build installs the published `@ton618io/cli@${TON_CLI_NPM_VERSION}` instead. Pass `--build-arg TON_CLI_NPM_VERSION=` to bake no CLI at all.

This is only a fallback. At turn start, the ton618 server syncs its own bundle to `$HOME/.ton618/cli` and puts it first on the agent's PATH. Sandboxes therefore run the server's CLI whenever the server ships one.

The build runs `verify.sh`, which fails unless `ton --version` exits 0 and prints a version. That version is written to `/opt/ton618/cli/VERSION`. `template_smoke.py` fails if `ton` is missing or prints no version. For an image built without the fallback, run it with `EXPECT_TON=0`.
