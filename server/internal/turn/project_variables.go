package turn

import (
	"context"
	"sort"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A project's environment variables reach agents on people's own computers too (TON-370). They
// are set for the agent's process only: never in a shell file, never on disk. Cloud sandboxes
// get theirs from cloud_inject.go.
//
// Whoever edits the project is not the person whose computer it is, so a variable that makes
// programs run code, load other settings or send traffic elsewhere is left out there. In a
// sandbox it can only affect the sandbox.

// maxProjectVariableBytes keeps one value below what Linux accepts for a new process (128 KiB).
const maxProjectVariableBytes = 100 << 10

// blockedVariablePrefixes and blockedVariables are compared in upper case: npm and curl also
// read lower-case names, and zsh ties `path` to PATH.
var blockedVariablePrefixes = []string{
	"TON618_",
	// The agent itself: its model address, sign-in, settings and how it starts commands.
	"ANTHROPIC_", "CLAUDE", "OPENAI_", "CODEX_", "OPENCODE", "MCP_",
	// The system's program loader, and shells.
	"LD_", "DYLD_", "GLIBC_", "GCONV_", "MALLOC_", "BASH", "ZSH", "KSH", "FISH_", "XDG_",
	// Git, SSH and GitHub: hooks, helpers, other accounts.
	"GIT_", "SSH_", "GH_", "SUDO_",
	// Language runtimes and package managers: preloaded code, other registries, wrappers.
	"NODE_", "NPM_", "YARN_", "PNPM_", "BUN_", "DENO_", "COREPACK_", "PYTHON", "PIP_", "UV_",
	"POETRY_", "PDM_", "CONDA_", "PERL", "RUBY", "GEM_", "BUNDLE_", "JAVA", "_JAVA", "JDK_",
	"MAVEN_", "GRADLE_", "PHP", "COMPOSER_", "LUA_", "R_", "JULIA_", "CARGO", "RUST", "GO",
	"CGO_", "DOTNET_", "CORECLR_", "MSBUILD", "NUGET_", "MAKE", "CMAKE_", "NIX_", "HOMEBREW_",
	// Other tools whose settings can name a program to run.
	"DOCKER_", "KUBE", "HELM_", "CLOUDSDK_", "TF_CLI_", "LESS", "ELECTRON_", "PLAYWRIGHT_", "PUPPETEER_",
	"ANSIBLE_", "CCACHE_", "GCC_", "QT_", "GTK_", "GNUPG", "KRB5", "DIRENV_", "ASDF_", "MISE_", "NVM_",
	"VOLTA_", "FNM_", "PYENV_", "RBENV_", "ERL_", "ELIXIR_", "TMUX", "VIM", "NVIM_", "EMACS", "FZF_", "PSQL",
	// Where traffic goes and which certificates count.
	"SSL_", "CURL_", "OPENSSL_", "RES_",
}

// blockedVariableSuffixes usually name a program to run, its options, or code to load, whatever
// the tool (RSYNC_RSH, TAR_OPTIONS, RIPGREP_CONFIG_PATH, ESBUILD_BINARY_PATH, SBT_OPTS).
var blockedVariableSuffixes = []string{
	"_RSH", "_SSH", "_ASKPASS", "_EDITOR", "_PAGER", "_SHELL", "_COMMAND", "_CMD", "_EXEC", "_WRAPPER",
	"_LAUNCHER", "_BINARY", "_BIN", "_BINARY_PATH", "_EXECUTABLE", "_EXECUTABLE_PATH", "_PRELOAD",
	"_OPTIONS", "_OPTS", "_FLAGS", "_ARGS", "_RC", "_RCFILE", "_CONFIG_PATH", "_CONFIG_FILE", "_CONFIG_DIR",
	"LIBRARY_PATH", "INCLUDE_PATH", "MODULE_PATH", "_MODULES", "_PLUGIN", "_PLUGINS", "PLUGIN_PATH", "_PLUGIN_DIR",
}

var blockedVariables = variableSet(`
	PATH FPATH CDPATH MANPATH HOME USER LOGNAME SHELL PWD OLDPWD TMPDIR TMP TEMP IFS ENV ZDOTDIR
	PS1 PS2 PS4 PROMPT_COMMAND SHELLOPTS HISTFILE TERMINFO TERMCAP INPUTRC
	EDITOR VISUAL FCEDIT PAGER MANPAGER BROWSER VIMINIT EXINIT WGETRC
	CC CXX CPP LD AR CFLAGS CXXFLAGS LDFLAGS CLASSPATH VIRTUAL_ENV PKG_CONFIG PKG_CONFIG_PATH
	CPATH LIBPATH COMPILER_PATH DEVELOPER_DIR SDKROOT CHROME_PATH HOSTALIASES LOCALDOMAIN SCREENRC
	HTTP_PROXY HTTPS_PROXY ALL_PROXY FTP_PROXY NO_PROXY REQUESTS_CA_BUNDLE
	AWS_CONFIG_FILE AWS_SHARED_CREDENTIALS_FILE AWS_CA_BUNDLE AWS_ENDPOINT_URL BOTO_CONFIG`)

// allowedVariables are harmless and common, although a prefix above matches them.
var allowedVariables = variableSet(`
	NODE_ENV PYTHONUNBUFFERED PYTHONDONTWRITEBYTECODE RUST_LOG RUST_BACKTRACE
	GOOGLE_CLIENT_ID GOOGLE_CLIENT_SECRET GOOGLE_API_KEY GOOGLE_CLOUD_PROJECT`)

func variableSet(names string) map[string]bool {
	set := map[string]bool{}
	for _, n := range strings.Fields(names) {
		set[n] = true
	}
	return set
}

// variableAllowedOnComputer reports whether a project variable may be set on someone's computer.
func variableAllowedOnComputer(name, value string) bool {
	up := strings.ToUpper(name)
	if !validEnvName(name) || strings.ContainsRune(value, 0) || len(value) > maxProjectVariableBytes || blockedVariables[up] {
		return false
	}
	if allowedVariables[up] {
		return true
	}
	for _, p := range blockedVariablePrefixes {
		if strings.HasPrefix(up, p) {
			return false
		}
	}
	for _, s := range blockedVariableSuffixes {
		if strings.HasSuffix(up, s) {
			return false
		}
	}
	return true
}

// addProjectVariables adds the thread's project variables to env, the agent's environment on
// someone's computer. A name env already has keeps its value (the target's, the captain's and
// ton618's own win). It returns how many it set and the names it left out.
func (c *Coordinator) addProjectVariables(ctx context.Context, thread protocol.Thread, env map[string]string) (set int, leftOut []string) {
	projectID := strings.TrimSpace(thread.ProjectID)
	if persona, ok := c.botProjectPersona(ctx, thread); ok {
		projectID = strings.TrimSpace(persona.ProjectID)
	}
	if projectID == "" || env == nil {
		return 0, nil
	}
	proj, err := c.store.GetProject(ctx, projectID)
	if err != nil || (proj.WorkspaceID != "" && thread.WorkspaceID != "" && proj.WorkspaceID != thread.WorkspaceID) {
		return 0, nil
	}
	for name, value := range c.projectVariables(ctx, &proj) {
		if !variableAllowedOnComputer(name, value) {
			leftOut = append(leftOut, name)
		} else if _, taken := env[name]; !taken {
			env[name] = value
			set++
		}
	}
	sort.Strings(leftOut)
	return set, leftOut
}

// leftOutVariablesNote tells the agent which project variables it doesn't have, so a missing one
// is not a mystery. Names only.
func leftOutVariablesNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "These project variables are not set on this computer, because they could change how programs run on it: " +
		strings.Join(names, ", ") + ". If one is needed, tell the user to set it on this computer."
}
