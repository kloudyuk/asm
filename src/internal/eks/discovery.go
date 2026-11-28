package eks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"

	"asm/internal/config"
	"asm/internal/process"
)

// Cluster identifies an EKS cluster in the selected region.
type Cluster struct{ Name, Region string }

var eksNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)

// ListClusters lists only the selected region, using normal CLI pagination.
func ListClusters(ctx context.Context, profile, region string, environment []string, run process.AWSRunner) ([]Cluster, error) {
	if !config.ValidRegion(region) {
		return nil, errors.New("invalid AWS region")
	}
	data, err := process.QueryAWS(ctx, run, environment, profile, region, "eks", "list-clusters")
	if err != nil {
		return nil, fmt.Errorf("list EKS clusters in %s: %w", region, err)
	}
	var response struct{ Clusters []string }
	if json.Unmarshal(data, &response) != nil {
		return nil, errors.New("AWS CLI returned invalid cluster data")
	}
	var clusters []Cluster
	seen := map[string]bool{}
	for _, name := range response.Clusters {
		if !eksNamePattern.MatchString(name) {
			return nil, errors.New("AWS CLI returned an invalid cluster name")
		}
		if !seen[name] {
			clusters = append(clusters, Cluster{Name: name, Region: region})
			seen[name] = true
		}
	}
	if len(clusters) == 0 {
		return nil, fmt.Errorf("no EKS clusters found in %s", region)
	}
	sort.Slice(clusters, func(i, j int) bool { return clusters[i].Name < clusters[j].Name })
	return clusters, nil
}
