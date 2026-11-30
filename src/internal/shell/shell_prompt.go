package shell

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/term"

	"asm/internal/process"
)

var connectionVariables = []string{"AWS_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE", "KUBECONFIG", "ASM_PROFILE", "ASM_REGION", "ASM_CLUSTER", "ASM_PROMPT", "ASM_EXECUTABLE", "ASM_SHELL_DIRECTORY", "ASM_SHELL_KIND"}

// Keep the selected environment separate from variables changed by startup files.
// Variable names are static; values stay in the environment and are never eval'd.
func connectionStartup() string {
	var script strings.Builder
	fmt.Fprintf(&script, "unset %s || exit 1\n", strings.Join(process.AWSOverrideVariables(), " "))
	for _, key := range connectionVariables {
		fmt.Fprintf(&script, `if [ "$ASM_SELECTED_%s_SET" = 1 ]; then
  export %s="$ASM_SELECTED_%s" || exit 1
else
  unset %s || exit 1
fi
unset ASM_SELECTED_%s ASM_SELECTED_%s_SET
`, key, key, key, key, key, key)
	}
	return script.String()
}

func snapshotConnection(environment []string) []string {
	for _, key := range connectionVariables {
		value, set := environmentValue(environment, key)
		environment = process.WithEnvironment(environment, "ASM_SELECTED_"+key, value)
		environment = process.WithEnvironment(environment, "ASM_SELECTED_"+key+"_SET", boolString(set))
	}
	return environment
}

const bashStartup = `if [ -r /etc/profile ]; then
  . /etc/profile
fi
if [ -r "$HOME/.bash_profile" ]; then
  . "$HOME/.bash_profile"
elif [ -r "$HOME/.bash_login" ]; then
  . "$HOME/.bash_login"
elif [ -r "$HOME/.profile" ]; then
  . "$HOME/.profile"
elif [ -r "$HOME/.bashrc" ]; then
  . "$HOME/.bashrc"
fi
`

// Hook-local connection variables use shell dynamic scope: exports/unsets in
// user hooks disappear on return, while aliases/tools and unrelated hook effects
// remain. Copy current values each time so manual changes between prompts work.
func promptHookScope() string {
	var script strings.Builder
	seen := map[string]bool{}
	for _, key := range append(process.AWSOverrideVariables(), connectionVariables...) {
		if seen[key] {
			continue
		}
		seen[key] = true
		fmt.Fprintf(&script, `if [ "${%s+x}" = x ]; then
  local -x %s="$%s"
else
  local %s
  unset %s
fi
`, key, key, key, key, key)
	}
	return script.String()
}

const promptStatus = `function __asm_prompt_status { return "$1"; }
`

func bashPrompt() string {
	return `__asm_user_prompt_commands=("${PROMPT_COMMAND[@]}")
` + promptStatus + `function __asm_user_prompt {
  local __asm_status=$?
` + promptHookScope() + `  local __asm_command
  for __asm_command in "${__asm_user_prompt_commands[@]}"; do
    __asm_prompt_status "$__asm_status"
    eval "$__asm_command"
    __asm_status=$?
  done
  return "$__asm_status"
}
function __asm_prompt {
  local __asm_status=$?
  PS1=$ASM_PROMPT
  return "$__asm_status"
}
unset PROMPT_COMMAND
PROMPT_COMMAND='__asm_user_prompt; __asm_prompt'
PS1=$ASM_PROMPT
`
}

// Enter through ENV before loading profiles, since a login profile can change
// which file ENV selects. Source the effective ENV after both profiles.
const shStartup = `if [ "$ASM_USER_ENV_SET" = 1 ]; then
  export ENV="$ASM_USER_ENV"
else
  unset ENV
fi
unset ASM_USER_ENV ASM_USER_ENV_SET
if [ -r /etc/profile ]; then
  . /etc/profile
fi
if [ -r "$HOME/.profile" ]; then
  . "$HOME/.profile"
fi
if [ -n "${ENV-}" ] && [ -r "$ENV" ]; then
  case "$ENV" in
    /*) . "$ENV" ;;
    *) . "./$ENV" ;;
  esac
fi
`

// Startup files are sourced at top level: putting them inside a function would
// make typeset declarations in Zsh user configuration local to that function.
func zshStartup(name string, first, last bool, connection string) string {
	var script strings.Builder
	if first {
		script.WriteString(`typeset -g __asm_directory=$ZDOTDIR
typeset -g __asm_user_zdotdir=$ASM_USER_ZDOTDIR
typeset -g __asm_user_zdotdir_set=$ASM_USER_ZDOTDIR_SET
`)
	}
	script.WriteString(`if [ "$__asm_user_zdotdir_set" = 1 ]; then
  ZDOTDIR=$__asm_user_zdotdir
  export ZDOTDIR
else
  unset ZDOTDIR
fi
`)
	fmt.Fprintf(&script, "if [ -r \"${ZDOTDIR-$HOME}/%s\" ]; then\n  . \"${ZDOTDIR-$HOME}/%s\"\nfi\n", name, name)
	if last {
		script.WriteString(zshFinish(connection))
	} else {
		script.WriteString(`__asm_user_zdotdir=${ZDOTDIR-}
__asm_user_zdotdir_set=${+ZDOTDIR}
if [[ -o rcs ]]; then
  ZDOTDIR=$__asm_directory
  export ZDOTDIR
else
`)
		// unsetopt RCS skips later startup files, including our .zlogin proxy.
		// Finish here without re-enabling files that the user explicitly disabled.
		script.WriteString(zshFinish(connection))
		script.WriteString("fi\n")
	}

	return script.String()
}

func zshFinish(connection string) string {
	// Assigning to a readonly Zsh parameter aborts the startup file before a
	// following || exit can run. Detect that case before restoring any values.
	var guards strings.Builder
	for _, key := range append(process.AWSOverrideVariables(), connectionVariables...) {
		fmt.Fprintf(&guards, `if [[ ${(t)%s} == *readonly* ]]; then
  print -u2 'asm: cannot restore the selected connection: readonly %s'
  exit 1
fi
`, key, key)
	}
	return guards.String() + connection + `typeset -ga __asm_user_prompt_functions
__asm_user_prompt_functions=("${precmd_functions[@]}")
if (( $+functions[precmd] )); then
  functions -c precmd __asm_original_precmd || exit 1
  __asm_user_prompt_functions=(__asm_original_precmd "${__asm_user_prompt_functions[@]}")
fi
precmd_functions=()
` + promptStatus + `function __asm_user_prompt {
  local __asm_status=$?
` + promptHookScope() + `  local __asm_command
  for __asm_command in "${__asm_user_prompt_functions[@]}"; do
    if (( ! $+functions[$__asm_command] )); then continue; fi
    __asm_prompt_status "$__asm_status"
    "$__asm_command" || return $?
    __asm_status=$?
  done
  return "$__asm_status"
}
function precmd {
  __asm_user_prompt
  local __asm_status=$?
  PS1=$ASM_PROMPT
  RPS1=
  return "$__asm_status"
}
PS1=$ASM_PROMPT
RPS1=
unset __asm_directory __asm_user_zdotdir __asm_user_zdotdir_set
`
}

func environmentValue(environment []string, name string) (string, bool) {
	for index := len(environment) - 1; index >= 0; index-- {
		if value, ok := strings.CutPrefix(environment[index], name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// Prompt strings are interpreted by shells, so display names must contain no
// control characters, command/parameter substitutions or shell prompt escapes.
func promptName(value string) string {
	if value == "" {
		return "?"
	}
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.@+:/- ", r) {
			return r
		}
		return '?'
	}, value)
}

func terminalColor(environment []string) bool {
	noColor, _ := environmentValue(environment, "NO_COLOR")
	terminal, _ := environmentValue(environment, "TERM")
	return noColor == "" && terminal != "" && terminal != "dumb"
}

func prompt(shell string, environment []string, stderr io.Writer) string {
	file, tty := stderr.(*os.File)
	color := terminalColor(environment) && tty && term.IsTerminal(file.Fd())
	return formatPrompt(shell, environment, color)
}

func formatPrompt(shell string, environment []string, color bool) string {
	profile, _ := environmentValue(environment, "ASM_PROFILE")
	region, _ := environmentValue(environment, "ASM_REGION")
	cluster, _ := environmentValue(environment, "ASM_CLUSTER")
	profile = promptName(profile)
	if color {
		switch shell {
		case "bash":
			profile = "\\[\x1b[1;36m\\]" + profile + "\\[\x1b[0m\\]"
		case "zsh":
			profile = "%{\x1b[1;36m%}" + profile + "%{\x1b[0m%}"
		}
	}
	value := profile + " | " + promptName(region)
	if cluster != "" {
		value += " | " + promptName(cluster)
	}
	return value + " > "
}

const welcomeArt = `.----------.
| asm >_   |`

func welcomeStartup(environment []string, output io.Writer) string {
	file, ok := output.(*os.File)
	if !ok || !term.IsTerminal(file.Fd()) {
		return ""
	}
	width, _, _ := term.GetSize(file.Fd())
	top, _, _ := strings.Cut(welcomeArt, "\n")
	banner := welcomeArt
	if width > 0 && width < len(top) {
		banner = "ASM session"
	}
	if terminalColor(environment) {
		banner = "\x1b[1;36m" + banner + "\x1b[0m"
	}
	// Only the fixed banner and color escapes go into the shell source.
	return "command printf '\\n%s\\n\\n' '" + banner + "'\n"
}

func prepareShell(shell string, environment []string, directory string, output, stderr io.Writer) ([]string, []string, error) {
	kind := filepath.Base(shell)
	environment = process.WithEnvironment(environment, "ASM_SHELL_KIND", kind)
	files := map[string]string{}
	args := []string{"-il"}
	connection := connectionStartup() + accessShortcuts(kind) + welcomeStartup(environment, output)
	switch kind {
	case "bash":
		files["bashrc"] = bashStartup + connection + bashPrompt()
		args = []string{"--rcfile", filepath.Join(directory, "bashrc"), "-i"}
	case "zsh":
		original, set := environmentValue(environment, "ZDOTDIR")
		environment = process.WithEnvironment(environment, "ASM_USER_ZDOTDIR", original)
		environment = process.WithEnvironment(environment, "ASM_USER_ZDOTDIR_SET", boolString(set))
		environment = process.WithEnvironment(environment, "ZDOTDIR", directory)
		for _, name := range []string{".zshenv", ".zprofile", ".zshrc", ".zlogin"} {
			files[name] = zshStartup(name, name == ".zshenv", name == ".zlogin", connection)
		}
	case "sh", "dash", "ksh":
		args = []string{"-i"}
		original, set := environmentValue(environment, "ENV")
		environment = process.WithEnvironment(environment, "ASM_USER_ENV", original)
		environment = process.WithEnvironment(environment, "ASM_USER_ENV_SET", boolString(set))
		environment = process.WithEnvironment(environment, "ENV", filepath.Join(directory, "shrc"))
		files["shrc"] = shStartup + connection + "PS1=$ASM_PROMPT\n"
	default:
		return nil, nil, fmt.Errorf("automatic shell prompts support Bash, Zsh and POSIX sh; shell %q is unsupported", shell)
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0600); err != nil {
			return nil, nil, fmt.Errorf("write temporary shell startup: %w", err)
		}
	}
	environment = process.WithEnvironment(environment, "ASM_PROMPT", prompt(kind, environment, stderr))
	return args, snapshotConnection(environment), nil
}

func boolString(value bool) string {
	if value {
		return "1"
	}
	return "0"
}
