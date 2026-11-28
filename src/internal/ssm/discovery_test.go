package ssm

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDiscoveryUsesSelectedContextAndEveryReservation(t *testing.T) {
	got, err := ListInstances(context.Background(), "selected", "eu-west-1", []string{"AWS_PROFILE=selected"}, func(ctx context.Context, args, environment []string) ([]byte, error) {
		if args[0] != "ec2" || args[1] != "describe-instances" {
			t.Fatal("wrong API")
		}
		joined := strings.Join(args, " ")
		for _, value := range []string{"--filters Name=instance-state-name,Values=running", "--profile selected", "--region eu-west-1", "--output json", "--no-cli-pager"} {
			if !strings.Contains(joined, value) {
				t.Fatal("discovery lost filters or context")
			}
		}
		if strings.Contains(joined, "--no-paginate") || strings.Contains(joined, "--max-items") {
			t.Fatal("discovery truncated pagination")
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 45*time.Second {
			t.Fatal("unbounded discovery")
		}
		if !reflect.DeepEqual(environment, []string{"AWS_PROFILE=selected"}) {
			t.Fatal("discovery replaced environment")
		}
		return []byte(`{"Reservations":[{"Instances":[{"InstanceId":"i-0123456789abcdef1","State":{"Name":"running"},"PrivateIpAddress":"10.0.0.1","Tags":[{"Key":"Name","Value":"web"}]},{"InstanceId":"i-0123456789abcdef2","State":{"Name":"stopped"}}]},{"Instances":[{"InstanceId":"i-0123456789abcdef3","State":{"Name":"running"},"PrivateIpAddress":"10.0.0.3","Tags":[{"Key":"Name","Value":"web"}]},{"InstanceId":"i-01234567","State":{"Name":"running"}},{"InstanceId":"i-0123456789abcdef1","State":{"Name":"running"}}]}]}`), nil
	})
	want := []Instance{{ID: "i-01234567"}, {ID: "i-0123456789abcdef1", Name: "web", PrivateIP: "10.0.0.1"}, {ID: "i-0123456789abcdef3", Name: "web", PrivateIP: "10.0.0.3"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("instances=%v error=%v", got, err)
	}
}
func TestDiscoveryFailureAndInvalidData(t *testing.T) {
	for _, test := range []struct {
		name, data string
		failure    error
	}{
		{name: "API failure", failure: errors.New("synthetic query failure")},
		{name: "invalid JSON", data: "private-invalid-json"},
		{name: "empty", data: `{"Reservations":[]}`},
		{name: "invalid ID", data: `{"Reservations":[{"Instances":[{"InstanceId":"--malicious","State":{"Name":"running"}}]}]}`},
		{name: "invalid IP", data: `{"Reservations":[{"Instances":[{"InstanceId":"i-01234567","State":{"Name":"running"},"PrivateIpAddress":"private-invalid-ip"}]}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := ListInstances(context.Background(), "selected", "eu-west-1", nil, func(context.Context, []string, []string) ([]byte, error) { return []byte(test.data), test.failure })
			if err == nil || strings.Contains(err.Error(), "private-") {
				t.Fatal("failed discovery was ignored or raw data leaked")
			}
		})
	}
	if _, err := ListInstances(context.Background(), "selected", "bad-region", nil, func(context.Context, []string, []string) ([]byte, error) {
		t.Fatal("invalid region reached AWS")
		return nil, nil
	}); err == nil {
		t.Fatal("invalid region accepted")
	}
}
