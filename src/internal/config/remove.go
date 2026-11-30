package config

import (
	"fmt"
	"sort"
	"strings"
)

// RemoveProfile removes exactly one named profile, refusing to break references
// from other AWS config profiles. It leaves all remaining bytes unchanged.
func (doc *AWSDocument) RemoveProfile(name string) error {
	if name == "default" {
		return fmt.Errorf("default is reserved and cannot be removed")
	}
	if name == "" || !doc.HasProfile(name) {
		return fmt.Errorf("AWS profile %q does not exist", name)
	}
	var references []string
	for _, other := range doc.Profiles() {
		if other == name {
			continue
		}
		section := "profile " + other
		if other == "default" {
			section = "default"
		}
		source, err := doc.Value(section, "source_profile")
		if err != nil {
			return err
		}
		if source == name {
			references = append(references, other)
		}
	}
	if err := profileReferenceError(name, references); err != nil {
		return err
	}
	for index, section := range doc.sections {
		if section.name == "profile "+name {
			doc.sections = append(doc.sections[:index], doc.sections[index+1:]...)
			return nil
		}
	}
	return nil
}

// CheckSharedCredentialsRemoval rechecks both collisions and source-profile references
// in the credentials file. It reads metadata only and never modifies that file.
func CheckSharedCredentialsRemoval(name string) error {
	doc, err := sharedCredentialsDocument()
	if err != nil {
		return err
	}
	if err := sharedCredentialsConflict(doc, name); err != nil {
		return err
	}
	var references []string
	for _, section := range doc.sections {
		source, err := doc.Value(section.name, "source_profile")
		if err != nil {
			return err
		}
		if source == name {
			references = append(references, section.name+" (shared credentials)")
		}
	}
	return profileReferenceError(name, references)
}

func profileReferenceError(name string, references []string) error {
	if len(references) == 0 {
		return nil
	}
	sort.Strings(references)
	for i := range references {
		references[i] = fmt.Sprintf("%q", references[i])
	}
	return fmt.Errorf("cannot remove profile %q: used as source_profile by %s; resolve these references first", name, strings.Join(references, ", "))
}
