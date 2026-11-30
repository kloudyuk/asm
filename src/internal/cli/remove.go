package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	cfg "asm/internal/config"
)

func removeCommand(deps configureDependencies) *cobra.Command {
	command := &cobra.Command{Use: "remove [profile]", Short: "Review and remove one named AWS configuration profile", Args: cobra.MaximumNArgs(1)}
	command.ValidArgsFunction = completeRemovableProfiles
	command.RunE = func(cmd *cobra.Command, args []string) error {
		name := ""
		if len(args) == 1 {
			name = args[0]
			if name == "" {
				return errors.New("a profile name is required")
			}
		}
		return removeProfile(cmd.Context(), name, cmd.InOrStdin(), cmd.OutOrStdout(), deps)
	}
	return command
}

func completeRemovableProfiles(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	names, directive := completeProfiles(cmd, args, prefix)
	var choices []string
	for _, name := range names {
		if name != "default" {
			choices = append(choices, name)
		}
	}
	return choices, directive
}

func removeProfile(ctx context.Context, name string, input io.Reader, output io.Writer, deps configureDependencies) (result error) {
	defer func() {
		if errors.Is(result, errSelectionCancelled) {
			fmt.Fprintln(output, "No profiles removed.")
			result = nil
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	if name == "default" {
		return errors.New("default is reserved and cannot be removed")
	}
	unlock, err := cfg.LockConfiguration()
	if err != nil {
		return err
	}
	defer unlock()
	awsPath, err := cfg.AWSConfigPath()
	if err != nil {
		return err
	}
	prefsPath, err := cfg.PreferencesPath()
	if err != nil {
		return err
	}
	awsFile, err := cfg.Snapshot(awsPath)
	if err != nil {
		return err
	}
	prefsFile, err := cfg.Snapshot(prefsPath)
	if err != nil {
		return err
	}
	doc, err := cfg.ParseAWSConfig(awsFile.Data)
	if err != nil {
		return err
	}
	prompt := prompter{ctx: ctx, in: input, out: output, fields: deps.fields}
	if name == "" {
		var names, labels []string
		for _, candidate := range doc.ProfileNames() {
			if candidate == "default" {
				continue
			}
			summary, err := cfg.ProfileSummary(doc, candidate)
			if err != nil {
				return err
			}
			names = append(names, candidate)
			labels = append(labels, fmt.Sprintf("%q | %s", candidate, summary))
		}
		if len(names) == 0 {
			fmt.Fprintln(output, "No removable profiles configured.")
			return nil
		}
		index, err := prompt.one("Choose a profile to remove", labels, -1)
		if err != nil {
			return err
		}
		name = names[index]
	}
	summary, err := cfg.ProfileSummary(doc, name)
	if err != nil {
		return err
	}
	if err := doc.RemoveProfile(name); err != nil {
		return err
	}
	if err := cfg.CheckSharedCredentialsRemoval(name); err != nil {
		return err
	}
	fmt.Fprintf(output, "Remove ENTIRE profile %q from %s.\n%s\nSSO sessions and asm preferences will be kept.\n", name, awsPath, summary)
	confirmed, err := prompt.confirm(fmt.Sprintf("Remove profile %q? (y/n)", name))
	if err != nil {
		return err
	}
	if !confirmed {
		fmt.Fprintln(output, "No profiles removed.")
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cfg.CheckSharedCredentialsRemoval(name); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	backups, err := deps.save(awsFile, prefsFile, doc.Bytes(), prefsFile.Data)
	for _, path := range backups {
		fmt.Fprintf(output, "Backup: %s\n", path)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(output, "Removed profile %q.\n", name)
	return nil
}
