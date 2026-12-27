package version

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testReleaseLocation = "https://github.com/zsuroy/ctty/releases/download/v9.9.9/checksums.txt"

func TestCheckForUpdatesAcceptsStandardRedirectStatuses(t *testing.T) {
	codes := []int{
		http.StatusMovedPermanently, // 301
		http.StatusFound,            // 302 (GitHub's normal response)
		http.StatusSeeOther,         // 303
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
		http.StatusOK, // 200 with a Location header, as before
	}
	for _, code := range codes {
		t.Run(fmt.Sprintf("status_%d", code), func(t *testing.T) {
			var gotMethod, gotUA string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod, gotUA = r.Method, r.Header.Get("User-Agent")
				w.Header().Set("Location", testReleaseLocation)
				w.WriteHeader(code)
			}))
			defer srv.Close()

			info, err := checkForUpdates(context.Background(), "v1.4.3", srv.URL, http.DefaultTransport)
			if err != nil {
				t.Fatalf("checkForUpdates(status %d) error = %v", code, err)
			}
			if !info.Available || info.CurrentVer != "v1.4.3" || info.LatestVer != "v9.9.9" {
				t.Fatalf("checkForUpdates(status %d) = %+v, want available v1.4.3 -> v9.9.9", code, info)
			}
			if want := "https://github.com/zsuroy/ctty/releases/tag/v9.9.9"; info.ReleaseURL != want {
				t.Errorf("ReleaseURL = %q, want %q", info.ReleaseURL, want)
			}
			if gotMethod != http.MethodHead {
				t.Errorf("method = %q, want HEAD", gotMethod)
			}
			if gotUA != "ctty/v1.4.3" {
				t.Errorf("User-Agent = %q, want ctty/v1.4.3", gotUA)
			}
		})
	}
}

func TestCheckForUpdatesRejectsNonRedirectsAndMissingTag(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		location string
		wantErr  string
	}{
		{"server error", http.StatusInternalServerError, testReleaseLocation, "status 500"},
		{"forbidden", http.StatusForbidden, testReleaseLocation, "status 403"},
		{"not modified", http.StatusNotModified, testReleaseLocation, "status 304"},
		{"empty location", http.StatusFound, "", "could not determine latest version"},
		{"unrelated location", http.StatusMovedPermanently, "https://example.com/other", "could not determine latest version"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.location != "" {
					w.Header().Set("Location", tc.location)
				}
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			_, err := checkForUpdates(context.Background(), "v1.4.3", srv.URL, http.DefaultTransport)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("checkForUpdates error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestCheckForUpdatesNotFoundAndDev(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	info, err := checkForUpdates(context.Background(), "v1.4.3", srv.URL, http.DefaultTransport)
	if err != nil || info.Available || info.CurrentVer != "v1.4.3" {
		t.Fatalf("404 check = (%+v, %v), want up-to-date without error", info, err)
	}
	if requests != 1 {
		t.Fatalf("expected 1 request, got %d", requests)
	}

	info, err = checkForUpdates(context.Background(), "dev", srv.URL, http.DefaultTransport)
	if err != nil || info.Available || info.CurrentVer != "dev" {
		t.Fatalf("dev check = (%+v, %v), want up-to-date without error", info, err)
	}
	if requests != 1 {
		t.Fatalf("dev version should not make an HTTP request, got %d total", requests)
	}
}

func TestCheckForUpdatesHonorsContextDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := checkForUpdates(ctx, "v1.4.3", srv.URL, http.DefaultTransport)
	if err == nil {
		t.Fatal("expected an error when the update check is cancelled")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("context deadline was not honored: took %v", elapsed)
	}
}
