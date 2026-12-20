package api

// cloudShellBootstrapScript launches an interactive login zsh shell when available,
// seeding ~/.zshrc from /etc/skel/.zshrc (or a minimal prompt on older images without one
// so zsh-newuser-install never blocks the terminal), and falls back cleanly to /bin/bash -l
// on older images that lack zsh.
const cloudShellBootstrapScript = `z=""; if [ -x /bin/zsh ]; then z=/bin/zsh; elif [ -x /usr/bin/zsh ]; then z=/usr/bin/zsh; fi; if [ -n "$z" ]; then export SHELL="$z"; h="${HOME:-/home/user}"; if [ ! -e "$h/.zshrc" ]; then if [ -r /etc/skel/.zshrc ]; then cp /etc/skel/.zshrc "$h/.zshrc" 2>/dev/null || true; elif [ ! -e "$h/.zshenv" ] && [ ! -e "$h/.zprofile" ] && [ ! -e "$h/.zlogin" ]; then printf '%s\n' 'PROMPT="%n@%m:%~%# "' > "$h/.zshrc" 2>/dev/null || true; fi; fi; exec "$z" -l; else export SHELL=/bin/bash; exec /bin/bash -l; fi`

func defaultCloudShellCmd() []string {
	return []string{"/bin/sh", "-lc", cloudShellBootstrapScript}
}
