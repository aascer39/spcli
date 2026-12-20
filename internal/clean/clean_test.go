package clean

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCachePlanKeep(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	files := []struct {
		name string
		size int
		age  time.Duration
	}{
		{"new.zip", 100, 0},
		{"mid.zip", 200, time.Hour},
		{"old.zip", 300, 2 * time.Hour},
	}
	for _, f := range files {
		p := filepath.Join(cache, f.name)
		if err := os.WriteFile(p, make([]byte, f.size), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(-f.age)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	remove, removeBytes, total, err := CachePlan(root, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 600 {
		t.Errorf("total = %d", total)
	}
	if removeBytes != 500 {
		t.Errorf("removeBytes = %d", removeBytes)
	}
	if len(remove) != 2 {
		t.Fatalf("remove count = %d", len(remove))
	}
	for _, f := range remove {
		if filepath.Base(f.Path) == "new.zip" {
			t.Error("newest file should be kept")
		}
	}

	remove, _, _, err = CachePlan(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(remove) != 3 {
		t.Errorf("keep=0 remove count = %d", len(remove))
	}
}

func TestCachePlanMissingDir(t *testing.T) {
	remove, _, total, err := CachePlan(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(remove) != 0 || total != 0 {
		t.Errorf("expected empty plan, got %v %d", remove, total)
	}
}

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{
		0:          "0 B",
		512:        "512 B",
		1024:       "1.0 KiB",
		1536:       "1.5 KiB",
		1048576:    "1.0 MiB",
		1073741824: "1.0 GiB",
	}
	for in, want := range cases {
		if got := HumanBytes(in); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
