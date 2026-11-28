package ssm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"

	"asm/internal/config"
	"asm/internal/process"
)

// Instance identifies a running EC2 target and its selector metadata.
type Instance struct{ ID, Name, PrivateIP string }

var instanceIDPattern = regexp.MustCompile(`^i-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)

// ListInstances retrieves running EC2 instances using normal CLI pagination.
// EC2 tags are data, never command arguments or executable shell text.
func ListInstances(ctx context.Context, profile, region string, environment []string, run process.AWSRunner) ([]Instance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !config.ValidRegion(region) {
		return nil, errors.New("invalid AWS region")
	}
	data, err := process.QueryAWS(ctx, run, environment, profile, region, "ec2", "describe-instances", "--filters", "Name=instance-state-name,Values=running")
	if err != nil {
		return nil, fmt.Errorf("list EC2 instances in %s: %w", region, err)
	}
	var response struct {
		Reservations []struct {
			Instances []struct {
				InstanceID, PrivateIPAddress string
				State                        struct{ Name string }
				Tags                         []struct{ Key, Value string }
			}
		}
	}
	if json.Unmarshal(data, &response) != nil {
		return nil, errors.New("AWS CLI returned invalid EC2 instance data")
	}
	instances := []Instance{}
	seen := map[string]bool{}
	for _, reservation := range response.Reservations {
		for _, item := range reservation.Instances {
			if !instanceIDPattern.MatchString(item.InstanceID) {
				return nil, errors.New("AWS CLI returned an invalid EC2 instance ID")
			}
			// Defensively ignore instances that changed state during discovery.
			if item.State.Name != "running" {
				continue
			}
			if item.PrivateIPAddress != "" {
				if address, err := netip.ParseAddr(item.PrivateIPAddress); err != nil || !address.Is4() {
					return nil, errors.New("AWS CLI returned an invalid EC2 private IP")
				}
			}
			if seen[item.InstanceID] {
				continue
			}
			seen[item.InstanceID] = true
			name := ""
			for _, tag := range item.Tags {
				if tag.Key == "Name" {
					name = tag.Value
					break
				}
			}
			instances = append(instances, Instance{ID: item.InstanceID, Name: name, PrivateIP: item.PrivateIPAddress})
		}
	}
	if len(instances) == 0 {
		return nil, fmt.Errorf("no running EC2 instances found in %s", region)
	}
	sort.Slice(instances, func(i, j int) bool {
		if instances[i].Name == instances[j].Name {
			return instances[i].ID < instances[j].ID
		}
		return instances[i].Name < instances[j].Name
	})
	return instances, nil
}
