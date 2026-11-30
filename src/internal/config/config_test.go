package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAWSConfigPreservesUnrelatedContentAndComments(t *testing.T) {
	original := []byte("# keep this\r\n[profile old] # friendly comment\r\nregion = eu-west-1\r\ns3 =\r\n  addressing_style = path\r\n\r\n[services local]\r\ns3 =\r\n  endpoint_url = http://localhost:9000")
	doc, err := ParseAWSConfig(original)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(doc.Bytes(), original) {
		t.Fatal("parse changed original bytes")
	}
	if err := doc.Set("profile new", "sso_session", "admin"); err != nil {
		t.Fatal(err)
	}
	doc.SeparateSections()
	if !bytes.HasPrefix(doc.Bytes(), original) {
		t.Fatal("unrelated config changed")
	}
	if !strings.Contains(string(doc.Bytes()), "localhost:9000\r\n\r\n[profile new]") {
		t.Fatal("missing blank line or changed line endings")
	}
	doc, err = ParseAWSConfig([]byte("[sso-session admin]"))
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Set("sso-session admin", "sso_region", "eu-west-1"); err != nil {
		t.Fatal(err)
	}
	if string(doc.Bytes()) != "[sso-session admin]\nsso_region = eu-west-1\n" {
		t.Fatalf("bad header insertion: %q", doc.Bytes())
	}
}

func TestAWSConfigRejectsAmbiguousSectionsAndKeys(t *testing.T) {
	if _, err := ParseAWSConfig([]byte("[profile one]\n[profile one]\n")); err == nil {
		t.Fatal("duplicate section accepted")
	}
	doc, err := ParseAWSConfig([]byte("[profile one]\nregion = a\nregion = b\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Set("profile one", "region", "c"); err == nil {
		t.Fatal("duplicate key accepted")
	}
}

func TestAWSConfigEditsIndentedPropertyWithoutChangingNestedBlock(t *testing.T) {
	const original = "[profile one]\n  region = eu-west-1 # workload\ns3 =\n  region = nested-value\n"
	doc, err := ParseAWSConfig([]byte(original))
	if err != nil {
		t.Fatal(err)
	}
	if region, err := doc.Value("profile one", "region"); err != nil || region != "eu-west-1" {
		t.Fatalf("region=%q error=%v", region, err)
	}
	if err := doc.Set("profile one", "region", "us-east-1"); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Bytes()); got != strings.Replace(original, "eu-west-1", "us-east-1", 1) {
		t.Fatalf("unexpected edit: %q", got)
	}
}

func TestSaveBackupsRollbackAndConcurrentEditDetection(t *testing.T) {
	for _, scenario := range []string{"success", "rollback", "concurrent"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			awsPath := filepath.Join(dir, "aws")
			prefsPath := filepath.Join(dir, "prefs")
			os.WriteFile(awsPath, []byte("old AWS"), 0600)
			os.WriteFile(prefsPath, []byte("old prefs"), 0600)
			awsFile, _ := Snapshot(awsPath)
			prefsFile, _ := Snapshot(prefsPath)
			if scenario == "concurrent" {
				os.WriteFile(awsPath, []byte("external edit"), 0600)
			}
			rename := os.Rename
			if scenario == "rollback" {
				rename = func(from, to string) error {
					if to == prefsFile.path {
						return errors.New("injected rename failure")
					}
					return os.Rename(from, to)
				}
			}
			backups, err := saveConfigurationWithRename(awsFile, prefsFile, []byte("new AWS"), []byte("new prefs"), rename)
			if (err != nil) != (scenario != "success") {
				t.Fatalf("err=%v", err)
			}
			got, _ := os.ReadFile(awsPath)
			prefs, _ := os.ReadFile(prefsPath)
			switch scenario {
			case "success":
				if string(got) != "new AWS" || string(prefs) != "new prefs" {
					t.Fatal("not saved")
				}
			case "rollback":
				if string(got) != "old AWS" || string(prefs) != "old prefs" {
					t.Fatal("not rolled back")
				}
			case "concurrent":
				if string(got) != "external edit" || string(prefs) != "old prefs" {
					t.Fatal("concurrent edit overwritten")
				}
			}
			if scenario != "concurrent" {
				if len(backups) != 2 {
					t.Fatal("backups missing")
				}
				for _, path := range backups {
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != 0600 {
						t.Fatal("unsafe backup")
					}
				}
			}
		})
	}
}

func TestNewFileSaveFailureRemovesOnlyNewAWSFile(t *testing.T) {
	dir := t.TempDir()
	awsFile, _ := Snapshot(filepath.Join(dir, "aws"))
	prefsFile, _ := Snapshot(filepath.Join(dir, "prefs"))
	_, err := saveConfigurationWithRename(awsFile, prefsFile, []byte("aws"), []byte("prefs"), func(from, to string) error {
		if to == prefsFile.path {
			return errors.New("fail")
		}
		return os.Rename(from, to)
	})
	if err == nil {
		t.Fatal("save succeeded")
	}
	if _, err := os.Stat(awsFile.path); !os.IsNotExist(err) {
		t.Fatal("new AWS file not removed")
	}
}

func TestAWSConfigUnderstandsAWSPropertySyntax(t *testing.T) {
	data := []byte("[profile\talias] ; keep header\nSSO_SESSION : \"admin\" # keep session\nsso_account_id=123456789012\nsso_role_name = AdministratorAccess\nregion = eu-west-1 ; keep region comment\ns3 =\n  region = nested-value\n")
	doc, err := ParseAWSConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	names, err := doc.Bindings("admin", RoleBinding{AccountID: "123456789012", Role: "AdministratorAccess"})
	if err != nil || len(names) != 1 || names[0] != "alias" {
		t.Fatalf("bindings=%v err=%v", names, err)
	}
	if err := doc.Set("profile alias", "region", "ap-southeast-1"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc.Bytes()), "region = ap-southeast-1 ; keep region comment") || !strings.Contains(string(doc.Bytes()), "  region = nested-value") {
		t.Fatal("comments/nested settings lost")
	}
}

func TestPreferencesConcurrentEditRollsBackAWSWithoutOverwritingEditor(t *testing.T) {
	dir := t.TempDir()
	awsPath := filepath.Join(dir, "aws")
	prefsPath := filepath.Join(dir, "prefs")
	os.WriteFile(awsPath, []byte("old AWS"), 0600)
	os.WriteFile(prefsPath, []byte("old prefs"), 0600)
	awsFile, _ := Snapshot(awsPath)
	prefsFile, _ := Snapshot(prefsPath)
	_, err := saveConfigurationWithRename(awsFile, prefsFile, []byte("new AWS"), []byte("new prefs"), func(from, to string) error {
		if err := os.Rename(from, to); err != nil {
			return err
		}
		if to == awsPath {
			return os.WriteFile(prefsPath, []byte("external prefs"), 0600)
		}
		return nil
	})
	if err == nil {
		t.Fatal("concurrent preferences accepted")
	}
	awsData, _ := os.ReadFile(awsPath)
	prefsData, _ := os.ReadFile(prefsPath)
	if string(awsData) != "old AWS" || string(prefsData) != "external prefs" {
		t.Fatal("rollback lost existing or concurrent data")
	}
}
