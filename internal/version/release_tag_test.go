package version

import "testing"

// TestLatestTagFromLocationKeepsV verifies that the tag extracted from the
// releases/latest redirect keeps its leading "v". GitHub tags ctty releases as
// "v1.4.3"; stripping the "v" used to make the release URL point at a
// non-existent ".../releases/tag/1.4.3" (HTTP 404).
func TestLatestTagFromLocationKeepsV(t *testing.T) {
	tests := []struct {
		name string
		loc  string
		want string
	}{
		{
			name: "real release redirect",
			loc:  "https://github.com/zsuroy/ctty/releases/download/v1.4.3/checksums.txt",
			want: "v1.4.3",
		},
		{
			name: "prerelease tag",
			loc:  "https://github.com/zsuroy/ctty/releases/download/v2.0.0-beta.1/ctty_Linux_x86_64.tar.gz",
			want: "v2.0.0-beta.1",
		},
		{
			name: "tag without v is preserved as-is",
			loc:  "https://github.com/zsuroy/ctty/releases/download/1.4.3/checksums.txt",
			want: "1.4.3",
		},
		{
			name: "no marker",
			loc:  "https://github.com/zsuroy/ctty/releases/tag/v1.4.3",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := latestTagFromLocation(tt.loc); got != tt.want {
				t.Errorf("latestTagFromLocation(%q) = %q, want %q", tt.loc, got, tt.want)
			}
		})
	}
}

// TestUpdateInfoReleaseURL uses the exact redirect observed from GitHub's
// releases/latest endpoint and checks every field is derived from the verbatim
// tag, not a stripped one.
func TestUpdateInfoReleaseURL(t *testing.T) {
	loc := "https://github.com/zsuroy/ctty/releases/download/v1.4.3/checksums.txt"
	tag := latestTagFromLocation(loc)
	info := updateInfoFromTag("v1.4.2", tag)

	if info.LatestVer != "v1.4.3" {
		t.Errorf("LatestVer = %q, want %q", info.LatestVer, "v1.4.3")
	}
	wantURL := "https://github.com/zsuroy/ctty/releases/tag/v1.4.3"
	if info.ReleaseURL != wantURL {
		t.Errorf("ReleaseURL = %q, want %q", info.ReleaseURL, wantURL)
	}
	if info.ReleaseName != "ctty v1.4.3" {
		t.Errorf("ReleaseName = %q, want %q", info.ReleaseName, "ctty v1.4.3")
	}
	if !info.Available {
		t.Error("v1.4.2 -> v1.4.3 should report an available update")
	}
}

// TestUpdateInfoCompareStillWorksWithV confirms keeping the "v" in the tag
// does not break the numeric version comparison (parseVersion strips it).
func TestUpdateInfoCompareStillWorksWithV(t *testing.T) {
	tests := []struct {
		current string
		tag     string
		want    bool
	}{
		{"v1.4.2", "v1.4.3", true},
		{"v1.4.3", "v1.4.3", false},
		{"v1.5.0", "v1.4.3", false},
		{"v0.9.9", "v1.4.3", true},
	}
	for _, tt := range tests {
		info := updateInfoFromTag(tt.current, tt.tag)
		if info.Available != tt.want {
			t.Errorf("updateInfoFromTag(%q, %q).Available = %v, want %v",
				tt.current, tt.tag, info.Available, tt.want)
		}
	}
}
