package shell

import "fmt"

// Keep one implementation of every flow. Values stay in quoted arguments, and
// the separator allows profiles whose names match asm management commands.
// These definitions are loaded after user setup, inside the child shell only.
func accessShortcuts(shell string) string {
	script := "unalias eks ssm web 2>/dev/null || :\n"
	for _, mode := range []string{"ssm", "web"} {
		definition := mode + "()"
		if shell == "zsh" {
			// Zsh parses the surrounding startup conditional before unalias runs.
			// The function keyword prevents alias expansion in the definition itself.
			definition = "function " + mode
		}
		script += fmt.Sprintf(`%s { command "$ASM_EXECUTABLE" --%s --region "${AWS_REGION-}" "$@" -- "${AWS_PROFILE-}"; }
`, definition, mode)
	}
	definition := "eks()"
	if shell == "zsh" {
		definition = "function eks"
	}
	script += definition + ` {
  __asm_eks_request=$(command mktemp -d "$ASM_SHELL_DIRECTORY/eks.XXXXXXXX") || return 1
  if command "$ASM_EXECUTABLE" --eks --region "${AWS_REGION-}" "$@" --shell-update "$__asm_eks_request/update" -- "${AWS_PROFILE-}"; then
    if [ -f "$__asm_eks_request/update" ]; then
      if ( . "$__asm_eks_request/update" ); then
        . "$__asm_eks_request/update"
        __asm_eks_status=$?
        command rm -f "$__asm_eks_request/update" || return 1
      else
        __asm_eks_status=1
        command rm -rf "$__asm_eks_request" || return 1
      fi
    else
      __asm_eks_status=0
      command rm -rf "$__asm_eks_request" || return 1
    fi
  else
    __asm_eks_status=$?
    command rm -rf "$__asm_eks_request" || return 1
  fi
  unset __asm_eks_request
  return "$__asm_eks_status"
}
`
	return script
}
