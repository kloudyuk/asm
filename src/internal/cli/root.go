package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	authentication "asm/internal/auth"
	"asm/internal/browser"
	cfg "asm/internal/config"
	proc "asm/internal/process"
	profileshell "asm/internal/shell"
)

// Run composes the CLI and returns its process exit status.
func Run(version, commit string) int {
	root := newRoot(os.Stdin, os.Stdout, os.Stderr, authentication.NewService(), defaultConfigureDependencies(), defaultShellDependencies(), versionInfo{Version: version, Commit: commit})
	return execute(root, errorColorEnabled(os.Stderr))
}

func errorColorEnabled(output io.Writer) bool {
	file, ok := output.(*os.File)
	return ok && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && term.IsTerminal(file.Fd())
}

func execute(root *cobra.Command, color bool) int {
	if err := root.Execute(); err != nil {
		if cancellationOnly(err) {
			fmt.Fprintln(root.ErrOrStderr(), "Cancelled.")
			return 130
		}
		if status, ok := err.(*profileshell.ExitError); ok {
			return status.Code
		}
		if color {
			fmt.Fprintf(root.ErrOrStderr(), "\x1b[31mERROR: %v\x1b[0m\n", err)
		} else {
			fmt.Fprintf(root.ErrOrStderr(), "ERROR: %v\n", err)
		}
		return 1
	}
	return 0
}

// A cancelled operation may also report failed cleanup. Only suppress the error
// prefix when every leaf cause is cancellation, preserving actionable failures.
func cancellationOnly(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !cancellationOnly(cause) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return cancellationOnly(wrapped.Unwrap())
	}
	return errors.Is(err, context.Canceled)
}

func configureFlags(flags *pflag.FlagSet, options *configureOptions) {
	flags.StringVar(&options.StartURL, "start-url", "", "use this AWS start URL without prompting")
	flags.StringVar(&options.SSORegion, "sso-region", "", "use this Identity Center region without prompting")
	flags.StringVar(&options.ExpectedIdentity, "expected-identity", "", "use this expected Identity Center username without prompting")
	flags.StringVar(&options.Region, "region", "", "use this default AWS region for the profile without prompting")
	flags.BoolVar(&options.ForceLogin, "force-login", false, "authenticate again even when cached AWS tokens are usable")
}

func newRoot(input io.Reader, output, stderr io.Writer, auth authentication.Service, configureDeps configureDependencies, shellDeps profileshell.Dependencies, build versionInfo) *cobra.Command {
	root := &cobra.Command{Use: "asm [profile]", Short: "AWS Session Manager: configure profiles and open authenticated shells or the AWS Console", SilenceErrors: true, SilenceUsage: true}
	root.SetIn(input)
	root.SetOut(output)
	root.SetErr(stderr)
	shellOptions := profileshell.Options{}
	root.Args = cobra.MaximumNArgs(1)
	root.Flags().BoolVar(&shellOptions.EKS, "eks", false, "select an EKS cluster in the chosen region and use a temporary kubeconfig")
	root.Flags().BoolVar(&shellOptions.SSM, "ssm", false, "select a running EC2 instance and connect through AWS Session Manager")
	root.Flags().BoolVar(&shellOptions.Web, "web", false, "open the AWS Console in an isolated Incognito window using the verified SSO role")
	root.MarkFlagsMutuallyExclusive("eks", "ssm", "web")
	root.Flags().StringVar(&shellOptions.Region, "region", "", "use this AWS region without prompting")
	root.Flags().StringVar(&shellOptions.ShellUpdate, "shell-update", "", "internal EKS shell update destination")
	if err := root.Flags().MarkHidden("shell-update"); err != nil {
		panic(err)
	}
	root.ValidArgsFunction = completeProfiles
	root.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			if cmd.Flags().Changed("region") || cmd.Flags().Changed("eks") || cmd.Flags().Changed("ssm") || cmd.Flags().Changed("web") || cmd.Flags().Changed("shell-update") {
				return errors.New("a profile is required")
			}
			return cmd.Help()
		}
		if cmd.Flags().Changed("region") && shellOptions.Region == "" {
			return errors.New("--region requires an AWS region name")
		}
		if cmd.Flags().Changed("shell-update") && shellOptions.ShellUpdate == "" {
			return errors.New("--shell-update requires a destination")
		}
		return profileshell.Open(cmd.Context(), args[0], shellOptions, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), auth, shellDeps)
	}

	login := &cobra.Command{Use: "login <profile>", Short: "Log in through a disposable Incognito browser and verify identity", Args: cobra.ExactArgs(1)}
	login.RunE = func(cmd *cobra.Command, args []string) error {
		identity, err := auth.Authenticate(cmd.Context(), args[0], proc.SessionEnvironment(args[0]), authentication.Options{ForceLogin: true})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: verified %s\n", args[0], identity.Arn)
		return err
	}
	list := &cobra.Command{
		Use: "list", Short: "List profiles, configured regions and cached SSO token state",
		Long: "List profiles with effective configured regions and cached SSO token expiry without contacting AWS.\nUse --check to verify AWS access and expected identity without opening a browser.",
		Args: cobra.NoArgs,
	}
	check := list.Flags().Bool("check", false, "verify named SSO profiles with AWS; may refresh tokens, never opens a browser")
	list.RunE = func(cmd *cobra.Command, args []string) error {
		return listProfiles(cmd.Context(), cmd.OutOrStdout(), *check, auth)
	}
	options := configureOptions{}
	configureCmd := &cobra.Command{Use: "configure", Short: "Discover accessible roles and review AWS configuration changes", Args: cobra.NoArgs}
	configureFlags(configureCmd.Flags(), &options)
	configureCmd.RunE = func(cmd *cobra.Command, args []string) error {
		for _, flag := range []string{"expected-identity", "start-url", "sso-region", "region"} {
			value, err := cmd.Flags().GetString(flag)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed(flag) && value == "" {
				return fmt.Errorf("--%s requires a value", flag)
			}
		}
		return configure(cmd.Context(), options, cmd.InOrStdin(), cmd.OutOrStdout(), configureDeps)
	}
	removeCmd := removeCommand(configureDeps)
	consoleWorker := &cobra.Command{Use: browser.ConsoleWorkerCommand, Hidden: true, Args: cobra.NoArgs}
	consoleWorker.RunE = func(cmd *cobra.Command, _ []string) error {
		ready := os.NewFile(3, "console-startup")
		if info, err := ready.Stat(); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			ready.Close()
			return errors.New("Console helper requires a startup pipe")
		}
		return browser.RunConsoleWorker(cmd.Context(), cmd.InOrStdin(), ready)
	}
	for _, command := range []*cobra.Command{root, login, list, configureCmd, removeCmd, consoleWorker} {
		run := command.RunE
		command.RunE = func(cmd *cobra.Command, args []string) error {
			parent := cmd.Context()
			ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
			defer stop()
			cmd.SetContext(ctx)
			defer cmd.SetContext(parent)
			return run(cmd, args)
		}
	}
	login.ValidArgsFunction = completeProfiles
	root.AddCommand(login, list, configureCmd, removeCmd, consoleWorker, versionCommand(build))
	return root
}

func completeProfiles(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	doc, err := cfg.LoadAWSDocument()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	names := []string{}
	for _, name := range doc.ProfileNames() {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}
