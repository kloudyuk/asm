package eks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"asm/internal/config"
	"asm/internal/process"
)

// WithKubeconfig supplies an isolated kubeconfig for the callback's lifetime.
func WithKubeconfig(ctx context.Context, profile string, cluster Cluster, environment []string, run process.AWSRunner, callback func([]string) error) (result error) {
	directory, err := os.MkdirTemp("", "asm-eks-")
	if err != nil {
		return fmt.Errorf("create temporary EKS directory: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(directory); err != nil {
			result = errors.Join(result, fmt.Errorf("remove temporary EKS directory: %w", err))
		}
	}()
	environment, err = CreateKubeconfig(ctx, profile, cluster, environment, run, directory)
	if err != nil {
		return err
	}
	return callback(environment)
}

// CreateKubeconfig writes into a caller-owned private directory. The caller owns
// cleanup, allowing the same generation flow to update an existing asm shell.
func CreateKubeconfig(ctx context.Context, profile string, cluster Cluster, environment []string, run process.AWSRunner, directory string) ([]string, error) {
	if !config.ValidRegion(cluster.Region) || !eksNamePattern.MatchString(cluster.Name) {
		return nil, errors.New("invalid EKS cluster selection")
	}
	path := filepath.Join(directory, "kubeconfig")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, fmt.Errorf("create temporary kubeconfig: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	alias := profile + "/" + cluster.Region + "/" + cluster.Name
	if _, err := process.QueryAWS(ctx, run, environment, profile, cluster.Region, "eks", "update-kubeconfig", "--name", cluster.Name, "--kubeconfig", path, "--alias", alias); err != nil {
		return nil, fmt.Errorf("create kubeconfig for %s in %s: %w", cluster.Name, cluster.Region, err)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("AWS CLI did not create a nonempty regular kubeconfig file")
	}
	if err := os.Chmod(path, 0600); err != nil {
		return nil, fmt.Errorf("secure temporary kubeconfig: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return process.WithEnvironment(environment, "KUBECONFIG", path), nil
}
