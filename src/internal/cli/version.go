package cli

import (
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
)

type versionInfo struct {
	Version string
	Commit  string
}

func versionCommand(build versionInfo) *cobra.Command {
	return &cobra.Command{
		Use: "version", Short: "Print asm build version and commit", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			info, _ := debug.ReadBuildInfo()
			version := resolveVersion(info, build.Version, build.Commit)
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "version: %s (%s)\n", version.Version, version.Commit)
			return err
		},
	}
}

func resolveVersion(info *debug.BuildInfo, version, commit string) versionInfo {
	version, commit = strings.TrimSpace(version), strings.TrimSpace(commit)
	dirty := strings.HasSuffix(commit, "-dirty")
	commit = strings.TrimSuffix(commit, "-dirty")
	if info != nil {
		if version == "" && info.Main.Version != "(devel)" {
			version = strings.TrimSpace(info.Main.Version)
		}
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				if commit == "" {
					commit = strings.TrimSpace(setting.Value)
				}
			case "vcs.modified":
				dirty = dirty || setting.Value == "true"
			}
		}
	}
	if version == "" {
		version = "dev"
	}
	if commit == "" {
		commit = "unknown"
	}
	if len(commit) > 7 {
		commit = commit[:7]
	}
	if dirty && commit != "unknown" {
		commit += "-dirty"
	}
	return versionInfo{Version: version, Commit: commit}
}
