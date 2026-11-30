package shell

import "fmt"

// Keep one implementation of every flow. Values stay in quoted arguments, and
// the separator allows profiles whose names match asm management commands.
// These definitions are loaded after user setup, inside the child shell only.
func accessShortcuts(shell string) string {
	script := "unalias eks ssm web 2>/dev/null || :\n"
	for _, mode := range []string{"eks", "ssm", "web"} {
		definition := mode + "()"
		if shell == "zsh" {
			// Zsh parses the surrounding startup conditional before unalias runs.
			// The function keyword prevents alias expansion in the definition itself.
			definition = "function " + mode
		}
		script += fmt.Sprintf(`%s { command "$ASM_EXECUTABLE" --%s --region "${AWS_REGION-}" "$@" -- "${AWS_PROFILE-}"; }
`, definition, mode)
	}
	return script
}
