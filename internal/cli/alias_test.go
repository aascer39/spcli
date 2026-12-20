package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureProfileAliasCreatesAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "PowerShell", "Microsoft.PowerShell_profile.ps1")

	changed, err := ensureProfileAlias(path)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected profile to be created")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), aliasMarker) {
		t.Fatalf("profile missing alias marker:\n%s", data)
	}

	changed, err = ensureProfileAlias(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("second call should be a no-op")
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), aliasMarker) != 1 {
		t.Fatalf("alias block duplicated:\n%s", data)
	}
}

func TestEnsureProfileAliasAppendsToExistingProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.ps1")
	if err := os.WriteFile(path, []byte("# existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := ensureProfileAlias(path)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected profile to be updated")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "# existing\n") {
		t.Fatalf("existing content not preserved:\n%s", data)
	}
	if !strings.Contains(string(data), aliasMarker) {
		t.Fatalf("alias not appended:\n%s", data)
	}
}
