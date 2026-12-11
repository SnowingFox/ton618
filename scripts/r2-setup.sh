#!/usr/bin/env bash
# Sets up the Cloudflare R2 bucket for ton618 thread checkpoints (docs/machines/PLAN.md,
# "Checkpoint storage (R2)").
#
#   scripts/r2-setup.sh            # bucket ${TON618_R2_BUCKET:-ton618-checkpoints}
#   TON618_R2_BUCKET=x scripts/r2-setup.sh
#
# Needs a logged-in wrangler (`npx wrangler login` opens a browser once) or CLOUDFLARE_API_TOKEN
# with R2 edit rights. It is idempotent:
#   1. checks `wrangler whoami` and prints the account id,
#   2. creates the bucket when it is missing,
#   3. adds the lifecycle rules: ckpt/ objects expire after 14 days (a backstop: the server keeps
#      one checkpoint per thread and expires them after 7 days unused), incomplete multipart
#      uploads are aborted after 1 day,
#   4. prints how to create the S3 API token for the server (wrangler cannot mint R2 S3
#      credentials) and the TON618_R2_* lines for ~/.ton618/server.env.
# It never prints or stores secrets.
set -euo pipefail

BUCKET="${TON618_R2_BUCKET:-ton618-checkpoints}"
EXPIRE_DAYS="${TON618_R2_EXPIRE_DAYS:-14}"
ENV_FILE="${TON618_SERVER_ENV:-$HOME/.ton618/server.env}"
WRANGLER=(npx -y wrangler@latest)

say() { printf '\n==> %s\n' "$*"; }
die() {
	printf 'r2-setup: %s\n' "$*" >&2
	exit 1
}

command -v npx >/dev/null 2>&1 || die "npx (Node.js) is required"

say "Checking the Cloudflare login"
if ! whoami_json="$("${WRANGLER[@]}" whoami --json 2>/dev/null)"; then
	die "wrangler is not logged in. Run \`npx wrangler login\` (opens a browser) or export CLOUDFLARE_API_TOKEN, then re-run."
fi
accounts=()
while IFS= read -r line; do
	[ -n "$line" ] && accounts+=("$line")
done < <(printf '%s' "$whoami_json" | node -e '
	let s = ""; process.stdin.on("data", d => s += d).on("end", () => {
		const j = JSON.parse(s);
		for (const a of j.accounts || []) console.log(a.id + "\t" + a.name);
	});')
[ "${#accounts[@]}" -gt 0 ] || die "the logged-in Cloudflare user has no accounts"
ACCOUNT_ID="${CLOUDFLARE_ACCOUNT_ID:-}"
if [ -z "$ACCOUNT_ID" ]; then
	if [ "${#accounts[@]}" -gt 1 ]; then
		printf 'Accounts:\n'
		printf '  %s\n' "${accounts[@]}"
		die "several accounts: export CLOUDFLARE_ACCOUNT_ID=<id> and re-run"
	fi
	ACCOUNT_ID="${accounts[0]%%$'\t'*}"
fi
export CLOUDFLARE_ACCOUNT_ID="$ACCOUNT_ID"
printf 'Account id: %s\n' "$ACCOUNT_ID"

say "Bucket $BUCKET"
if "${WRANGLER[@]}" r2 bucket info "$BUCKET" >/dev/null 2>&1; then
	printf 'exists\n'
else
	"${WRANGLER[@]}" r2 bucket create "$BUCKET"
fi

say "Lifecycle rules"
rules="$("${WRANGLER[@]}" r2 bucket lifecycle list "$BUCKET" 2>/dev/null || true)"
if grep -q 'ckpt-expire' <<<"$rules"; then
	printf 'ckpt-expire: present\n'
else
	"${WRANGLER[@]}" r2 bucket lifecycle add "$BUCKET" ckpt-expire ckpt/ --expire-days "$EXPIRE_DAYS" --force
fi
if grep -q 'abort-multipart' <<<"$rules"; then
	printf 'abort-multipart: present\n'
else
	# No prefix: applies to the whole bucket (--force skips the "no prefix" confirmation).
	"${WRANGLER[@]}" r2 bucket lifecycle add "$BUCKET" abort-multipart "" --abort-multipart-days 1 --force
fi
"${WRANGLER[@]}" r2 bucket lifecycle list "$BUCKET"

say "S3 API token for the server"
cat <<EOF
wrangler cannot create R2 S3 credentials. Create them in the dashboard:

  1. Open https://dash.cloudflare.com/$ACCOUNT_ID/r2/api-tokens
  2. "Create Account API token" (or User API token):
       Permissions: Object Read & Write
       Specify bucket(s): $BUCKET only
       TTL: as you prefer
  3. Copy the Access Key ID and the Secret Access Key (shown once).

Then write them to $ENV_FILE (never commit or paste them anywhere else):

  install -m 600 /dev/null "$ENV_FILE"   # only if the file does not exist yet
  chmod 600 "$ENV_FILE"
  cat >>"$ENV_FILE" <<'ENV'
TON618_BLOB_DRIVER=r2
TON618_R2_ACCOUNT_ID=$ACCOUNT_ID
TON618_R2_BUCKET=$BUCKET
TON618_R2_ACCESS_KEY_ID=<access key id>
TON618_R2_SECRET_ACCESS_KEY=<secret access key>
ENV

The server reads TON618_* from its environment; load the file when starting it, e.g.
  set -a; . "$ENV_FILE"; set +a; ./bin/ton618-server
On start it logs "checkpoint storage: r2 bucket $BUCKET at https://$ACCOUNT_ID.r2.cloudflarestorage.com".

Check the credentials without touching the server (writes, reads and deletes one object under test/):
  (set -a; . "$ENV_FILE"; set +a; cd server && TON618_R2_LIVE_TEST=1 go test -count=1 -run TestR2Live -v ./internal/blobstore/)
EOF
