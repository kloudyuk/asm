package shell

import (
	"context"
	"errors"
	"fmt"
	"io"

	"asm/internal/auth"
	"asm/internal/config"
	"asm/internal/eks"
	"asm/internal/process"
	"asm/internal/ssm"
)

// Options selects a profile access mode with a single-region override.
type Options struct {
	SSM         bool
	EKS         bool
	Web         bool
	Region      string
	ShellUpdate string
}

// Dependencies shares selection and process seams across AWS, EKS and SSM modes.
type Dependencies struct {
	ChooseRegion   func(context.Context, []string, io.Reader, io.Writer) (int, error)
	ChooseInstance func(context.Context, []ssm.Instance, io.Reader, io.Writer) (int, error)
	SSM            func(context.Context, string, string, string, []string) error
	ChooseCluster  func(context.Context, []eks.Cluster, io.Reader, io.Writer) (int, error)
	AWS            process.AWSRunner
	Shell          func(context.Context, []string, io.Reader, io.Writer, io.Writer) error
	OpenBrowser    func(context.Context, string) error
}

// ErrSelectionCancelled cancels access selection without opening a local or remote shell.
var ErrSelectionCancelled = errors.New("shell selection cancelled")

// Open shares region selection and authentication before local or remote access.
func Open(ctx context.Context, profile string, options Options, input io.Reader, output, stderr io.Writer, service auth.Service, deps Dependencies) error {
	if options.ShellUpdate != "" {
		if !options.EKS || options.SSM || options.Web {
			return errors.New("shell updates require EKS access")
		}
		if err := validateShellUpdate(options.ShellUpdate); err != nil {
			return err
		}
	}
	if options.EKS && options.SSM {
		return errors.New("--eks and --ssm are mutually exclusive")
	}
	if options.Web && (options.EKS || options.SSM) {
		return errors.New("--web is mutually exclusive with --eks and --ssm")
	}
	if profile == "" {
		return errors.New("a profile is required")
	}
	var regions []string
	if options.Region != "" {
		var err error
		regions, err = config.NormalizeRegions([]string{options.Region})
		if err != nil {
			return err
		}
	}
	p, err := config.ReadProfile(profile)
	if err != nil {
		return err
	}
	if options.Web && p.Session == "" {
		return fmt.Errorf("--web requires a named SSO session for profile %q", profile)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if regions == nil {
		prefs, err := config.ReadPreferences()
		if err != nil {
			return err
		}
		regions, err = prefs.RegionsFor(p.AccountID, p.Region)
		if err != nil {
			return err
		}
	}
	region := regions[0]
	if options.Region == "" {
		index, err := deps.ChooseRegion(ctx, regions, input, output)
		if errors.Is(err, ErrSelectionCancelled) {
			if options.Web {
				fmt.Fprintln(output, "No AWS Console opened.")
				return nil
			}
			fmt.Fprintln(output, "No shell started.")
			return nil
		}
		if err != nil {
			return err
		}
		if index < 0 || index >= len(regions) {
			return errors.New("region selector returned no region")
		}
		region = regions[index]
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	environment := process.SessionEnvironment(profile)
	for key, value := range map[string]string{"AWS_REGION": region, "AWS_DEFAULT_REGION": region, "ASM_PROFILE": profile, "ASM_REGION": region, "ASM_CLUSTER": ""} {
		environment = process.WithEnvironment(environment, key, value)
	}
	if options.Web {
		signInURL, err := service.ConsoleURL(ctx, profile, region, environment)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := deps.OpenBrowser(ctx, signInURL); err != nil {
			return err
		}
		fmt.Fprintf(output, "Opened the AWS Console for profile %q in %s.\n", profile, region)
		return nil
	}
	if _, err := service.Authenticate(ctx, profile, environment, auth.Options{Region: region}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if options.SSM {
		fmt.Fprintf(output, "Profile %q. Discovering running EC2 instances in %s.\n", profile, region)
		instances, err := ssm.ListInstances(ctx, profile, region, environment, deps.AWS)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		index, err := deps.ChooseInstance(ctx, instances, input, output)
		if errors.Is(err, ErrSelectionCancelled) {
			fmt.Fprintln(output, "No SSM session started.")
			return nil
		}
		if err != nil {
			return err
		}
		if index < 0 || index >= len(instances) {
			return errors.New("instance selector returned no instance")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Fprintf(output, "Connecting to %s in %s, profile %q. Exit the remote shell to return.\n", instances[index].ID, region, profile)
		return deps.SSM(ctx, profile, region, instances[index].ID, environment)
	}
	launch := func(environment []string) error { return deps.Shell(ctx, environment, input, output, stderr) }
	if !options.EKS {
		fmt.Fprintf(output, "Opening shell for profile %q in %s. Exit the shell to return.\n", profile, region)
		return launch(environment)
	}
	fmt.Fprintf(output, "Profile %q. Discovering EKS clusters in %s.\n", profile, region)
	clusters, err := eks.ListClusters(ctx, profile, region, environment, deps.AWS)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	index, err := deps.ChooseCluster(ctx, clusters, input, output)
	if errors.Is(err, ErrSelectionCancelled) {
		if options.ShellUpdate != "" {
			fmt.Fprintln(output, "EKS context unchanged.")
		} else {
			fmt.Fprintln(output, "No shell started.")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if index < 0 || index >= len(clusters) {
		return errors.New("cluster selector returned no cluster")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cluster := clusters[index]
	environment = process.WithEnvironment(environment, "ASM_CLUSTER", cluster.Name)
	if options.ShellUpdate != "" {
		return updateEKS(ctx, profile, cluster, environment, deps.AWS, options.ShellUpdate, stderr)
	}
	fmt.Fprintf(output, "Opening shell for %s (%s), profile %q. Exit the shell to return.\n", cluster.Name, region, profile)
	return eks.WithKubeconfig(ctx, profile, cluster, environment, deps.AWS, launch)
}
