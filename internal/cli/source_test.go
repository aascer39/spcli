package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aascer39/spcli/internal/scoop"
)

func TestSourceAllDryRunPreservesSkippedAndPlanOrder(t *testing.T) {
	root := t.TempDir()
	cfg := setupCLIEnv(t, root)
	writeCLIFile(t, filepath.Join(root, "config.json"), `{"no_junction":true}`)
	for name, content := range map[string]string{
		"a-missing": `{"bucket":"main"}`, "b-broken": `wrong`,
		"c-current": `{"bucket":"extras"}`, "d-change": `{"bucket":"main"}`,
	} {
		writeCLIFile(t, filepath.Join(root, "apps", name, "1.0", "install.json"), content)
		if name != "a-missing" {
			writeCLIFile(t, filepath.Join(root, "buckets", "extras", "bucket", name+".json"), `{"version":"2.0"}`)
		}
	}
	stdout, stderr, code := runCLI(t, "--config", cfg, "source", "--all", "extras", "--dry-run", "--json")
	var result struct {
		Plans   []sourceAllPlan
		Skipped []string
	}
	err := json.Unmarshal([]byte(stdout), &result)
	if err != nil || code != 0 || stderr != "" ||
		!slices.Equal(result.Skipped, []string{"a-missing", "b-broken"}) ||
		!slices.Equal(result.Plans, []sourceAllPlan{{App: "d-change", From: "main", To: "extras", Changed: true}}) {
		t.Fatalf("dry run = %q, stderr=%q, code=%d, err=%v", stdout, stderr, code, err)
	}
}

func BenchmarkSourceAllDryRun(b *testing.B) {
	for _, tc := range []struct {
		name    string
		matches int
		custom  bool
	}{{"sparse", 10, false}, {"full", 120, false}, {"custom-metadata", 120, true}} {
		b.Run(tc.name, func(b *testing.B) {
			root := b.TempDir()
			writeCLIFile(b, filepath.Join(root, "config.json"), `{"no_junction":true}`)
			metadata := `{"bucket":"main","architecture":"64bit","hold":true}`
			if tc.custom {
				metadata = `{"bucket":"main","architecture":"64bit","hold":true,"custom":{"counters":[` +
					strings.Repeat("18446744073709551615,", 120) + `0]}}`
			}
			for i := range 120 {
				app := fmt.Sprintf("tool-%03d", i)
				writeCLIFile(b, filepath.Join(root, "apps", app, "1.0", "install.json"), metadata)
				if i < tc.matches {
					writeCLIFile(b, filepath.Join(root, "buckets", "extras", "bucket", app+".json"), `{"version":"2.0"}`)
				}
			}
			sink, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
			if err != nil {
				b.Fatal(err)
			}
			oldState, stdout := st, os.Stdout
			b.Cleanup(func() {
				st, os.Stdout = oldState, stdout
				_ = sink.Close()
			})
			st, os.Stdout = appState{sc: &scoop.Scoop{Root: root}, jsonOut: true}, sink
			b.ReportAllocs()
			for b.Loop() {
				if err := runSourceAll("extras", true, false, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
