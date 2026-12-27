package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// rewriteTransport routes GitHub release URLs to a local test server while
// counting requests per asset. Because http.Client with a nil Transport uses
// http.DefaultTransport, swapping it lets us probe the public Apply function
// without any new test seams.
type rewriteTransport struct {
	base   http.RoundTripper
	target *url.URL
	mu     sync.Mutex
	hits   map[string]int
	order  []string
}

func (tr *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	name := path.Base(req.URL.Path)
	tr.mu.Lock()
	tr.hits[name]++
	tr.order = append(tr.order, name)
	tr.mu.Unlock()

	clone := req.Clone(req.Context())
	clone.URL.Scheme = tr.target.Scheme
	clone.URL.Host = tr.target.Host
	clone.URL.Path = strings.TrimSuffix(tr.target.Path, "/") + "/" + name
	clone.URL.RawPath = ""
	clone.Host = ""
	return tr.base.RoundTrip(clone)
}

func (tr *rewriteTransport) count(name string) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.hits[name]
}

func (tr *rewriteTransport) sequence() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]string(nil), tr.order...)
}

func useLocalReleaseServer(t *testing.T, handler http.HandlerFunc) *rewriteTransport {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	tr := &rewriteTransport{
		base:   http.DefaultTransport,
		target: target,
		hits:   make(map[string]int),
	}
	orig := http.DefaultTransport
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = orig })
	return tr
}

// Apply used to download the full release archive before fetching
// checksums.txt, so an unreachable/incomplete checksum manifest still wasted
// a multi-megabyte download. These cases use only the public Apply API so they
// also compile against unpatched code.
func TestApplyChecksChecksumsBeforeDownload(t *testing.T) {
	cases := []struct {
		name      string
		checksums string
		status    int
	}{
		{"checksums-404", "", http.StatusNotFound},
		{"asset-missing-from-checksums", "0000000000000000000000000000000000000000000000000000000000000000  other_asset.tar.gz\n", http.StatusOK},
		{"malformed-digest", "not-a-sha256  " + assetName() + "\n", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := useLocalReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/checksums.txt" {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.checksums))
					return
				}
				_, _ = w.Write([]byte("archive payload that should never be requested"))
			})
			var phases []string
			err := Apply(context.Background(), func(phase, _ string) {
				phases = append(phases, phase)
			})
			if err == nil {
				t.Fatal("expected Apply to fail when checksums cannot be validated")
			}
			if got := tr.count("checksums.txt"); got != 1 {
				t.Fatalf("checksums.txt was requested %d times, want 1 (err: %v)", got, err)
			}
			if got := tr.count(assetName()); got != 0 {
				t.Fatalf("archive was requested %d times before checksums were validated", got)
			}
			for _, phase := range phases {
				if phase == "downloading" {
					t.Fatal("download phase started before checksums were validated")
				}
			}
		})
	}
}

// buildCurrentPlatformArchive builds an in-memory release archive in the
// format extractBinary expects for the OS running the tests.
func buildCurrentPlatformArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	if runtime.GOOS != "windows" {
		return buildFakeTarGz(t, files)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Happy-path guard: checksums are fetched first, then the archive, and the
// verified binary is handed to the replacement step.
func TestApplyHappyPathOrder(t *testing.T) {
	bin := []byte("\x7fELFfake-verified-binary")
	archive := buildCurrentPlatformArchive(t, map[string]string{
		"LICENSE":                     "mit",
		binaryEntryName(runtime.GOOS): string(bin),
	})
	sum := sha256.Sum256(archive)
	wantHex := hex.EncodeToString(sum[:])

	tr := useLocalReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checksums.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", wantHex, assetName())
		case "/" + assetName():
			_, _ = w.Write(archive)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	var replaced []byte
	orig := replaceExecutable
	replaceExecutable = func(payload []byte) error {
		replaced = append([]byte(nil), payload...)
		return nil
	}
	t.Cleanup(func() { replaceExecutable = orig })

	var phases []string
	if err := Apply(context.Background(), func(phase, _ string) {
		phases = append(phases, phase)
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	wantOrder := []string{"checksums.txt", assetName()}
	gotOrder := tr.sequence()
	if len(gotOrder) != len(wantOrder) || gotOrder[0] != wantOrder[0] || gotOrder[1] != wantOrder[1] {
		t.Fatalf("request order = %v, want %v", gotOrder, wantOrder)
	}
	if string(replaced) != string(bin) {
		t.Fatalf("replaced binary = %q, want %q", replaced, bin)
	}
	wantPhases := []string{"verifying", "downloading", "verified", "extracting", "applying", "success"}
	var uniq []string
	for _, p := range phases {
		if len(uniq) == 0 || uniq[len(uniq)-1] != p {
			uniq = append(uniq, p)
		}
	}
	if strings.Join(uniq, ",") != strings.Join(wantPhases, ",") {
		t.Fatalf("phases = %v, want %v", uniq, wantPhases)
	}
}
