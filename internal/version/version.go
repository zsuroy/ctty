package version

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	GitHubRepo = "zsuroy/ctty"

	// latestReleaseChecksumsURL resolves via a single hop to the tag of the
	// latest release without consuming the REST API's rate-limit quota.
	latestReleaseChecksumsURL = "https://github.com/" + GitHubRepo + "/releases/latest/download/checksums.txt"
	updateCheckTimeout        = 15 * time.Second
)

// RepoURL is the canonical GitHub repository URL.
func RepoURL() string {
	return "https://github.com/" + GitHubRepo
}

// UpdateInfo contains information about available updates
type UpdateInfo struct {
	Available   bool
	CurrentVer  string
	LatestVer   string
	ReleaseURL  string
	ReleaseName string
}

// parseVersion extracts version numbers from a version string (e.g., "v1.2.3" -> [1, 2, 3])
func parseVersion(version string) []int {
	// Remove 'v' prefix if present
	version = strings.TrimPrefix(version, "v")

	parts := strings.Split(version, ".")
	nums := make([]int, len(parts))

	for i, part := range parts {
		// Remove any non-numeric suffixes (e.g., "1-beta", "2-rc1").
		// A component that is empty or made only of separators ("1..2",
		// "1.-") yields no fields at all; treat it like any other
		// non-numeric component (0) instead of panicking on fields[0].
		fields := strings.FieldsFunc(part, func(r rune) bool {
			return r == '-' || r == '+' || r == '_'
		})
		if len(fields) == 0 {
			continue
		}
		numPart := fields[0]

		if num, err := strconv.Atoi(numPart); err == nil {
			nums[i] = num
		}
	}

	return nums
}

// compareVersions compares two version strings
// Returns: -1 if v1 < v2, 0 if v1 == v2, 1 if v1 > v2
func compareVersions(v1, v2 string) int {
	nums1 := parseVersion(v1)
	nums2 := parseVersion(v2)

	// Pad with zeros to make lengths equal
	maxLen := len(nums1)
	if len(nums2) > maxLen {
		maxLen = len(nums2)
	}

	for len(nums1) < maxLen {
		nums1 = append(nums1, 0)
	}
	for len(nums2) < maxLen {
		nums2 = append(nums2, 0)
	}

	// Compare each part
	for i := 0; i < maxLen; i++ {
		if nums1[i] < nums2[i] {
			return -1
		}
		if nums1[i] > nums2[i] {
			return 1
		}
	}

	return 0
}

// CheckForUpdates checks GitHub for the latest release of ctty.
//
// Instead of the REST API (60 req/h unauthenticated, routinely exhausted on
// shared IPs), it resolves the releases/latest/download/ redirect and reads
// the tag from the Location header — same data, no rate-limit quota.
func CheckForUpdates(ctx context.Context, currentVersion string) (*UpdateInfo, error) {
	return checkForUpdates(ctx, currentVersion, latestReleaseChecksumsURL, http.DefaultTransport)
}

// checkForUpdates is CheckForUpdates with an injectable URL and transport so
// redirect handling and deadline propagation can be tested offline.
func checkForUpdates(ctx context.Context, currentVersion, url string, transport http.RoundTripper) (*UpdateInfo, error) {
	// Skip version check if current version is "dev"
	if currentVersion == "dev" {
		return &UpdateInfo{
			Available:  false,
			CurrentVer: currentVersion,
		}, nil
	}
	if transport == nil {
		transport = http.DefaultTransport
	}

	// http.Client.Timeout has no effect on a direct RoundTrip call (we do not
	// follow the CDN redirect), so bound the request with a context deadline
	// instead. An earlier caller deadline still wins.
	ctx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "ctty/"+currentVersion)

	// Do NOT follow the final redirect to the CDN; the first hop carries
	// /releases/download/<tag>/ which is all we need.
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch latest release: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return &UpdateInfo{Available: false, CurrentVer: currentVersion}, nil
	}
	// GitHub normally answers 302, but a permanent redirect (301), a proxy
	// (307/308) or 303 all carry the same Location header with the release
	// tag; only reject statuses that cannot describe a release redirect.
	if resp.StatusCode != http.StatusOK && !isReleaseRedirectStatus(resp.StatusCode) {
		return nil, fmt.Errorf("GitHub returned status %d checking latest release", resp.StatusCode)
	}

	loc := resp.Header.Get("Location")
	tag := latestTagFromLocation(loc)
	if tag == "" {
		return nil, fmt.Errorf("could not determine latest version from redirect %q", loc)
	}

	return updateInfoFromTag(currentVersion, tag), nil
}

// isReleaseRedirectStatus reports whether code is one of the standard HTTP
// redirect statuses that can carry a GitHub release Location header.
func isReleaseRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// updateInfoFromTag builds the result from a resolved release tag. The tag is
// kept exactly as published (including a leading "v"): GitHub uses that
// verbatim string in release URLs (".../releases/tag/v1.4.3"), so stripping the
// "v" produced a broken 404 link and a version label inconsistent with the
// running binary. Version comparison still works because parseVersion strips
// the "v" itself, so keeping it here is safe for both v-prefixed and plain
// tags.
func updateInfoFromTag(currentVersion, tag string) *UpdateInfo {
	return &UpdateInfo{
		Available:   compareVersions(currentVersion, tag) < 0,
		CurrentVer:  currentVersion,
		LatestVer:   tag,
		ReleaseURL:  fmt.Sprintf("https://github.com/%s/releases/tag/%s", GitHubRepo, tag),
		ReleaseName: "ctty " + tag,
	}
}

// latestTagFromLocation extracts "<tag>" from a GitHub asset redirect like
// https://github.com/<owner>/<repo>/releases/download/<tag>/<asset>. The tag
// is returned verbatim (including a leading "v") because it is the canonical
// release identifier used in the release URL and shown to the user.
func latestTagFromLocation(loc string) string {
	const marker = "/releases/download/"
	i := strings.Index(loc, marker)
	if i < 0 {
		return ""
	}
	rest := loc[i+len(marker):]
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		rest = rest[:j]
	}
	return rest
}
