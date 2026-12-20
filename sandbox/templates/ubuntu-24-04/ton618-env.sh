# Interactive shell defaults for cloud sandboxes (PTY Shell tab + login shells).
export SHELL="${SHELL:-/usr/bin/zsh}"
export TERM="${TERM:-xterm-256color}"
export LANG="${LANG:-C.UTF-8}"
export LC_ALL="${LC_ALL:-C.UTF-8}"
export RUSTUP_HOME="${RUSTUP_HOME:-/usr/local/rustup}"
export GOPATH="${GOPATH:-$HOME/go}"
export PATH="$HOME/.local/bin:$HOME/go/bin:$HOME/.cargo/bin:/usr/local/go/bin:/usr/local/cargo/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
if [ -n "${BASH_VERSION:-}" ] && [ -n "${PS1:-}" ]; then
  PS1='\u@\h:\w\$ '
fi
