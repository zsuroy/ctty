// arm_asset_test.go guards the self-update download URL for 32-bit ARM,
// where goreleaser publishes separate armv6/armv7 archives. A plain "arm"
// token makes GitHub's /releases/latest/download/<asset> return 404, so the
// running binary must encode the GOARM variant it was built with.
package selfupdate

import (
	"strings"
	"testing"
)

// publishedAssets mirrors the asset names in the latest release's
// checksums.txt (fetched 2026-12-16). Every asset name ctty generates must be
// one of these or self-update downloads a 404 page and fails checksum
// verification.
var publishedAssets = map[string]bool{
	"ctty_Android_arm64.tar.gz": true,
	"ctty_Android_armv7.tar.gz": true,
	"ctty_Darwin_arm64.tar.gz":  true,
	"ctty_Darwin_x86_64.tar.gz": true,
	"ctty_Linux_arm64.tar.gz":   true,
	"ctty_Linux_armv6.tar.gz":   true,
	"ctty_Linux_armv7.tar.gz":   true,
	"ctty_Linux_i386.tar.gz":    true,
	"ctty_Linux_x86_64.tar.gz":  true,
	"ctty_Windows_i386.zip":     true,
	"ctty_Windows_x86_64.zip":   true,
}

func TestArchiveAssetNameForARMVariants(t *testing.T) {
	tests := []struct{ goos, goarch, arm, want string }{
		{"linux", "arm", "6", "ctty_Linux_armv6.tar.gz"},
		{"linux", "arm", "7", "ctty_Linux_armv7.tar.gz"},
		{"linux", "arm", "v6", "ctty_Linux_armv6.tar.gz"},
		{"linux", "arm", "", "ctty_Linux_armv7.tar.gz"}, // unknown GOARM -> common v7
		{"android", "arm", "7", "ctty_Android_armv7.tar.gz"},
		{"android", "arm", "", "ctty_Android_armv7.tar.gz"},
	}
	for _, tt := range tests {
		t.Run(tt.goos+"/"+tt.goarch+"/"+tt.arm, func(t *testing.T) {
			if got := archiveAssetNameFor(tt.goos, tt.goarch, tt.arm); got != tt.want {
				t.Fatalf("archiveAssetNameFor(%s, %s, %q) = %q, want %q", tt.goos, tt.goarch, tt.arm, got, tt.want)
			}
		})
	}
}

// The whole point of asset naming is to hit a URL that exists. Every platform
// combination built by .goreleaser.yaml must map to a published asset; the
// 32-bit ARM variants were the only ones that did not (plain "arm" 404s).
func TestArchiveAssetNameIsPublished(t *testing.T) {
	// GOARM only affects 32-bit arm. Linux ships v6 and v7; Android ships v7.
	platforms := []struct {
		goos, goarch string
		armVersions  []string
	}{
		{"linux", "amd64", []string{""}}, {"linux", "arm64", []string{""}},
		{"linux", "386", []string{""}}, {"linux", "arm", []string{"6", "7"}},
		{"windows", "amd64", []string{""}}, {"windows", "386", []string{""}},
		{"darwin", "amd64", []string{""}}, {"darwin", "arm64", []string{""}},
		{"android", "arm64", []string{""}}, {"android", "arm", []string{"7"}},
	}
	for _, p := range platforms {
		for _, arm := range p.armVersions {
			name := archiveAssetNameFor(p.goos, p.goarch, arm)
			if !publishedAssets[name] {
				t.Errorf("asset %q for %s/%s (GOARM=%s) is not a published release asset", name, p.goos, p.goarch, arm)
			}
		}
	}
}

func TestChecksumsResolveForARMAssets(t *testing.T) {
	// Tiny stand-in for checksums.txt: only the digest text matters, the asset
	// name must match exactly what archiveAssetNameFor produces for an ARM build.
	checksums := []byte(strings.Join([]string{
		"1111111111111111111111111111111111111111111111111111111111111111  ctty_Linux_armv6.tar.gz",
		"2222222222222222222222222222222222222222222222222222222222222222  ctty_Linux_armv7.tar.gz",
		"3333333333333333333333333333333333333333333333333333333333333333  ctty_Android_armv7.tar.gz",
	}, "\n"))
	for _, tt := range []struct{ goos, arm, want string }{
		{"linux", "6", "1111111111111111111111111111111111111111111111111111111111111111"},
		{"linux", "7", "2222222222222222222222222222222222222222222222222222222222222222"},
		{"android", "7", "3333333333333333333333333333333333333333333333333333333333333333"},
	} {
		asset := archiveAssetNameFor(tt.goos, "arm", tt.arm)
		got, err := expectedChecksum(checksums, asset)
		if err != nil {
			t.Fatalf("checksum for %s: %v", asset, err)
		}
		if got != tt.want {
			t.Fatalf("checksum for %s = %q, want %q", asset, got, tt.want)
		}
	}
}
