package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"charm.land/huh/v2"

	"asm/internal/browser"
	ekscore "asm/internal/eks"
	"asm/internal/process"
	profileshell "asm/internal/shell"
	"asm/internal/ssm"
)

func defaultShellDependencies() profileshell.Dependencies {
	return profileshell.Dependencies{ChooseRegion: selectRegion, ChooseCluster: selectEKSCluster, ChooseInstance: selectSSMInstance, SSM: ssm.Connect, AWS: process.RunAWS, Shell: profileshell.Run, OpenBrowser: browser.OpenConsole}
}

func regionSelectorForm(regions []string, selected *int) *huh.Form {
	return singleSelectorForm("Choose one AWS region", regions, selected)
}

func selectRegion(ctx context.Context, regions []string, input io.Reader, output io.Writer) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if len(regions) == 0 {
		return -1, errors.New("no regions available")
	}
	selected := -1
	if err := runForm(ctx, regionSelectorForm(regions, &selected), input, output); err != nil {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		if errors.Is(err, errSelectionCancelled) {
			return -1, profileshell.ErrSelectionCancelled
		}
		return -1, err
	}
	return selected, nil
}

func eksSelectorForm(clusters []ekscore.Cluster, selected *int) *huh.Form {
	labels := make([]string, 0, len(clusters))
	for _, cluster := range clusters {
		labels = append(labels, fmt.Sprintf("%s | %s", cluster.Name, cluster.Region))
	}
	return singleSelectorForm("Choose one EKS cluster", labels, selected)
}

func selectEKSCluster(ctx context.Context, clusters []ekscore.Cluster, input io.Reader, output io.Writer) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if len(clusters) == 0 {
		return -1, errors.New("no EKS clusters available")
	}
	selected := -1
	if err := runForm(ctx, eksSelectorForm(clusters, &selected), input, output); err != nil {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		if errors.Is(err, errSelectionCancelled) {
			return -1, profileshell.ErrSelectionCancelled
		}
		return -1, err
	}
	return selected, nil
}

func instanceSelectorForm(instances []ssm.Instance, selected *int) *huh.Form {
	labels := make([]string, 0, len(instances))
	for _, instance := range instances {
		name := strings.TrimSpace(strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return ' '
			}
			return r
		}, instance.Name))
		if name == "" {
			name = "(unnamed)"
		}
		ip := instance.PrivateIP
		if ip == "" {
			ip = "-"
		}
		labels = append(labels, fmt.Sprintf("%s | %s | %s", name, instance.ID, ip))
	}
	return singleSelectorForm("Choose one EC2 instance", labels, selected)
}
func selectSSMInstance(ctx context.Context, instances []ssm.Instance, input io.Reader, output io.Writer) (int, error) {
	if len(instances) == 0 {
		return -1, errors.New("no EC2 instances available")
	}
	selected := -1
	if err := runForm(ctx, instanceSelectorForm(instances, &selected), input, output); err != nil {
		if errors.Is(err, errSelectionCancelled) {
			return -1, profileshell.ErrSelectionCancelled
		}
		return -1, err
	}
	return selected, nil
}
