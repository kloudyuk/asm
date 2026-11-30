package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"asm/internal/eks"
	"asm/internal/process"
)

// The shell creates the request directory inside its parent-owned session
// directory. Refuse arbitrary destinations and symlinks before doing AWS work.
func validateShellUpdate(path string) error {
	root := os.Getenv("ASM_SHELL_DIRECTORY")
	request := filepath.Dir(path)
	kind := os.Getenv("ASM_SHELL_KIND")
	switch kind {
	case "bash", "zsh", "sh", "dash", "ksh":
	default:
		return errors.New("EKS shell updates require an active asm shell")
	}
	if !filepath.IsAbs(root) || filepath.Clean(path) != path || filepath.Base(path) != "update" || filepath.Dir(request) != root || !strings.HasPrefix(filepath.Base(request), "eks.") {
		return errors.New("invalid EKS shell update destination")
	}
	for _, dir := range []string{root, request} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			return errors.New("EKS shell update requires private session directories")
		}
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return errors.New("EKS shell update destination must not already exist")
	}
	return nil
}

func updateEKS(ctx context.Context, profile string, cluster eks.Cluster, environment []string, run process.AWSRunner, path string, stderr io.Writer) error {
	environment, err := eks.CreateKubeconfig(ctx, profile, cluster, environment, run, filepath.Dir(path))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateShellUpdate(path); err != nil {
		return err
	}
	environment = process.WithEnvironment(environment, "ASM_PROMPT", prompt(os.Getenv("ASM_SHELL_KIND"), environment, stderr))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create EKS shell update: %w", err)
	}
	data := "unset " + strings.Join(process.AWSOverrideVariables(), " ") + " || return 1\n"
	// Only context metadata is transferred. Never include credentials or arbitrary
	// AWS response data. Single quoting prevents shell expansion of every value.
	for _, key := range []string{"AWS_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "KUBECONFIG", "ASM_PROFILE", "ASM_REGION", "ASM_CLUSTER", "ASM_PROMPT"} {
		value, _ := environmentValue(environment, key)
		data += "export " + key + "='" + strings.ReplaceAll(value, "'", "'\"'\"'") + "' || return 1\n"
	}
	data += "PS1=$ASM_PROMPT || return 1\n"
	_, writeErr := io.WriteString(file, data)
	return errors.Join(writeErr, file.Close(), ctx.Err())
}
