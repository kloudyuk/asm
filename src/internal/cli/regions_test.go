package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"asm/internal/testutil"
)

func TestConfigureRegionsSaveAndCancel(t *testing.T) {
	for _, save := range []bool{true, false} {
		t.Run(map[bool]string{true: "save", false: "cancel"}[save], func(t *testing.T) {
			options, deps, role := wizardFixture(t)
			prefs := testutil.LoadPreferences(t)
			prefs.Regions = []string{"ap-southeast-1", "eu-west-1"}
			delete(prefs.Accounts, role.AccountID)
			if err := testutil.WritePreferences(prefs); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			answer := "no"
			if save {
				answer = "yes"
			}
			var output bytes.Buffer
			deps.fields.many = func(_ context.Context, title string, choices, selected []string, _ io.Reader, _ io.Writer) (regionSelection, error) {
				if strings.Join(selected, ",") != "ap-southeast-1,eu-west-1" {
					t.Fatal("saved region selections were not retained")
				}
				return regionSelection{Regions: []string{"ap-southeast-1", "eu-west-1"}}, nil
			}
			input := wizardInput("new-dev\n" + answer + "\n")
			if err := configure(context.Background(), options, strings.NewReader(input), &output, deps); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(output.String(), "Regions for account "+role.AccountID) {
				t.Fatal("region defaults or final preview missing")
			}
			after, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			if !save {
				if !bytes.Equal(before, after) {
					t.Fatal("cancel saved region preferences")
				}
				return
			}
			prefs = testutil.LoadPreferences(t)
			if !reflect.DeepEqual(prefs.Regions, []string{"ap-southeast-1", "eu-west-1"}) || !reflect.DeepEqual(prefs.Accounts[role.AccountID].Regions, []string{"ap-southeast-1", "eu-west-1"}) {
				t.Fatal("global or account regions not saved/normalized")
			}
			output.Reset()
			if err := configure(context.Background(), options, strings.NewReader(wizardInput("another-role-profile\nyes\n")), &output, deps); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(output.String(), "Regions for this account (comma-separated)") {
				t.Fatal("existing account asked for regions again")
			}
		})
	}
}
