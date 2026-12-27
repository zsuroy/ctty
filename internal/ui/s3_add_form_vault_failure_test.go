package ui

import (
	"testing"

	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/s3config"
	"github.com/zsuroy/ctty/internal/s3cred"
)

// TestS3AddFormVaultFailureKeepsSecretOnRename is a regression test: on a
// rename the S3 form used to delete the old secret key BEFORE writing the new
// one and did not roll s3.json back when the vault write failed. A failed
// vault write therefore left the site renamed in s3.json with no saved secret
// (and a retry blocked by the new name already existing). The new secret must
// be written first (and its error surfaced), with s3.json restored on failure
// and the old key removed only after the new value is safely stored.
func TestS3AddFormVaultFailureKeepsSecretOnRename(t *testing.T) {
	dir := isolateSiteFormVault(t)

	// Seed a site with a saved secret via a form whose vault is writable.
	seed := newS3AddForm(NewStyles(100), 100, 30, nil)
	seed.nameVal = "old"
	seed.secretKeyVal = "sekret"
	seed.submit()
	if !seed.done || seed.err != "" {
		t.Fatalf("seed submit: done=%v err=%q", seed.done, seed.err)
	}
	if secret, ok := s3cred.GetSecretKey("old"); !ok || secret != "sekret" {
		t.Fatalf("seed vault secret = %q,%v want sekret,true", secret, ok)
	}

	// Now make the vault unwritable and rename the site through the edit form.
	blockVault(t, dir)
	// Force the store to re-open against the blocked vault path.
	credential.ResetStoreForTest()

	old, ok := s3config.Find("old")
	if !ok {
		t.Fatal("seeded site not found")
	}
	form := newS3AddForm(NewStyles(100), 100, 30, &old)
	form.nameVal = "new"
	form.secretKeyVal = "sekret" // prefilled from the vault when editing
	form.submit()

	if form.done {
		t.Fatal("a failed vault write must not complete the form")
	}
	if form.err == "" {
		t.Fatal("a failed vault write must be reported to the user")
	}
	// s3.json must still hold the original site so a retry follows the
	// original path instead of hitting a duplicate-name error.
	sites, err := s3config.Load()
	if err != nil {
		t.Fatalf("Load after failed rename: %v", err)
	}
	if len(sites) != 1 || sites[0].Name != "old" {
		t.Fatalf("s3.json not rolled back after failed rename: %+v", sites)
	}
}

// TestS3AddFormVaultFailureOnAddIsReported checks the non-rename path: a
// failed vault write must not be silently swallowed and reported as success,
// and s3.json must be rolled back so the site can be retried.
func TestS3AddFormVaultFailureOnAddIsReported(t *testing.T) {
	dir := isolateSiteFormVault(t)
	blockVault(t, dir)

	form := newS3AddForm(NewStyles(100), 100, 30, nil)
	form.nameVal = "newsite"
	form.secretKeyVal = "sekret"
	form.submit()

	if form.done {
		t.Fatal("a failed vault write must not complete the form")
	}
	if form.err == "" {
		t.Fatal("a failed vault write must be reported to the user")
	}
	sites, err := s3config.Load()
	if err != nil {
		t.Fatalf("Load after failed add: %v", err)
	}
	if len(sites) != 0 {
		t.Fatalf("s3.json not rolled back after failed add: %+v", sites)
	}
}

// TestS3AddFormRenameMigratesSecretOnSuccess guards the success path: a
// healthy rename must move the saved secret to the new name and drop the old
// key, exactly as before the vault-failure hardening.
func TestS3AddFormRenameMigratesSecretOnSuccess(t *testing.T) {
	isolateSiteFormVault(t)

	seed := newS3AddForm(NewStyles(100), 100, 30, nil)
	seed.nameVal = "old"
	seed.secretKeyVal = "sekret"
	seed.submit()
	if !seed.done || seed.err != "" {
		t.Fatalf("seed submit: done=%v err=%q", seed.done, seed.err)
	}

	old, _ := s3config.Find("old")
	form := newS3AddForm(NewStyles(100), 100, 30, &old)
	if form.secretKeyVal != "sekret" {
		t.Fatalf("secret prefill = %q want sekret", form.secretKeyVal)
	}
	form.nameVal = "new"
	form.submit()
	if !form.done || form.err != "" {
		t.Fatalf("rename submit: done=%v err=%q", form.done, form.err)
	}
	if secret, ok := s3cred.GetSecretKey("new"); !ok || secret != "sekret" {
		t.Fatalf("renamed secret = %q,%v want sekret,true", secret, ok)
	}
	if _, ok := s3cred.GetSecretKey("old"); ok {
		t.Fatal("old vault key should be gone after a successful rename")
	}
	if _, ok := s3config.Find("old"); ok {
		t.Fatal("old site should be gone after a successful rename")
	}
	if _, ok := s3config.Find("new"); !ok {
		t.Fatal("new site should be present after a successful rename")
	}
}

// TestS3AddFormClearSecretOnEdit guards that clearing the secret key field
// while editing still removes the stored secret (regression guard for the
// conditional vault write).
func TestS3AddFormClearSecretOnEdit(t *testing.T) {
	isolateSiteFormVault(t)

	seed := newS3AddForm(NewStyles(100), 100, 30, nil)
	seed.nameVal = "keep"
	seed.secretKeyVal = "sekret"
	seed.submit()
	if !seed.done || seed.err != "" {
		t.Fatalf("seed submit: done=%v err=%q", seed.done, seed.err)
	}

	site, _ := s3config.Find("keep")
	form := newS3AddForm(NewStyles(100), 100, 30, &site)
	form.secretKeyVal = "" // user cleared the secret
	form.submit()
	if !form.done || form.err != "" {
		t.Fatalf("clear submit: done=%v err=%q", form.done, form.err)
	}
	if _, ok := s3cred.GetSecretKey("keep"); ok {
		t.Fatal("clearing the secret should remove the vault entry")
	}
	if _, ok := s3config.Find("keep"); !ok {
		t.Fatal("site should still exist after clearing the secret")
	}
}
