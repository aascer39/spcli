package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitRefSHA(t *testing.T) {
	gitDir := filepath.Join(t.TempDir(), ".git")
	if err := os.MkdirAll(filepath.Join(gitDir, "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	loose := "1111111111111111111111111111111111111111"
	packed := "2222222222222222222222222222222222222222"
	if err := os.WriteFile(filepath.Join(gitDir, "refs", "heads", "master"), []byte(loose+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packedContent := "# pack-refs with: peeled\n" + packed + " refs/remotes/origin/master\n"
	if err := os.WriteFile(filepath.Join(gitDir, "packed-refs"), []byte(packedContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitRefSHA(gitDir, "refs/heads/master"); got != loose {
		t.Errorf("loose ref = %q, want %q", got, loose)
	}
	if got := gitRefSHA(gitDir, "refs/remotes/origin/master"); got != packed {
		t.Errorf("packed ref = %q, want %q", got, packed)
	}
	if got := gitRefSHA(gitDir, "refs/heads/missing"); got != "" {
		t.Errorf("missing ref = %q, want empty", got)
	}
}
