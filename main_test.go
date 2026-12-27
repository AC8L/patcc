package main

import "testing"

func TestVersionFile(t *testing.T) {
	for text, ok := range map[string]bool{
		"0.1.0\n": true, "1.2.3": true, "1.0.0-rc.1\n": true,
		"": false, "v1.2.3\n": false, "1.2\n": false, "1.2.3 \n": false, "1.2.3\n\n": false,
	} {
		_, err := parseVersion(text)
		if (err == nil) != ok {
			t.Errorf("parseVersion(%q): %v", text, err)
		}
	}
	if _, err := parseVersion(versionFile); err != nil { // the file in the repository
		t.Error(err)
	}
}
