package upstream

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/aascer39/spcli/internal/github"
)

func TestOfficialRepo(t *testing.T) {
	ref, ok := OfficialRepo("extras")
	if !ok || ref.String() != "ScoopInstaller/Extras" {
		t.Fatalf("OfficialRepo(extras) = %v, %v", ref, ok)
	}
	ref, ok = OfficialRepo("Main")
	if !ok || ref.String() != "ScoopInstaller/Main" {
		t.Fatalf("OfficialRepo(Main) = %v, %v", ref, ok)
	}
	if _, ok := OfficialRepo("unknown"); ok {
		t.Fatal("unknown bucket should not resolve")
	}
}

func TestSaveLoadAndLoadAll(t *testing.T) {
	repoDir := t.TempDir()
	raw := []byte(`{"version":"1.0","description":"demo"}`)
	src := NewSource("extras", mustRef(t, "ScoopInstaller/Extras"), "", "bucket/demo.json", raw)
	if src.Ref != DefaultRef || src.UpstreamSHA256 != Hash(raw) || src.SyncedAt == "" || src.SyncMode != DefaultSyncMode {
		t.Fatalf("unexpected source: %+v", src)
	}
	if err := Save(repoDir, "demo", src); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(repoDir, "demo")
	if err != nil || !ok {
		t.Fatalf("Load: ok=%v err=%v", ok, err)
	}
	if got.Bucket != "extras" || got.Repo != "ScoopInstaller/Extras" || got.Path != "bucket/demo.json" {
		t.Errorf("unexpected loaded source: %+v", got)
	}
	var gotBase, wantBase map[string]any
	if err := json.Unmarshal(got.Baseline, &gotBase); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &wantBase); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotBase, wantBase) {
		t.Errorf("baseline = %s", got.Baseline)
	}
	all, err := LoadAll(repoDir)
	if err != nil || len(all) != 1 {
		t.Fatalf("LoadAll: %v %v", all, err)
	}
	if _, ok, err := Load(repoDir, "missing"); err != nil || ok {
		t.Errorf("missing app: ok=%v err=%v", ok, err)
	}
}

func TestSaveRejectsInvalidBaseline(t *testing.T) {
	repoDir := t.TempDir()
	src := Source{Repo: "a/b", Path: "bucket/x.json", Baseline: json.RawMessage(`{bad`)}
	if err := Save(repoDir, "x", src); err == nil {
		t.Fatal("expected error for invalid baseline")
	}
}

func TestHasCustomChanges(t *testing.T) {
	base := []byte(`{"version":"1.0","url":"https://old","description":"d","persist":"data"}`)
	generatedOnly := []byte(`{"version":"1.1","url":"https://new","description":"d","persist":"data"}`)
	if custom, err := HasCustomChanges(base, generatedOnly); err != nil || custom {
		t.Errorf("generated-only change reported custom=%v err=%v", custom, err)
	}
	custom := []byte(`{"version":"1.1","url":"https://new","description":"d","persist":"data","notes":"mine"}`)
	if custom, err := HasCustomChanges(base, custom); err != nil || !custom {
		t.Errorf("custom change reported custom=%v err=%v", custom, err)
	}
}

func TestMergeAdoptsUpstreamWhenOnlyGeneratedChanged(t *testing.T) {
	base := []byte(`{"version":"1.0","description":"d","installer":{"script":["old"]}}`)
	local := []byte(`{"version":"1.1","description":"d","installer":{"script":["old"]}}`)
	incoming := []byte(`{"version":"1.2","description":"d","installer":{"script":["new"]}}`)
	merged, conflicts, err := Merge(base, local, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Errorf("unexpected conflicts: %v", conflicts)
	}
	if string(merged) != string(incoming) {
		t.Errorf("expected raw incoming, got %s", merged)
	}
}

func TestMergePreservesLocalCustomFields(t *testing.T) {
	base := []byte(`{"version":"1.0","description":"d","persist":"data","installer":{"script":["old"]}}`)
	local := []byte(`{"version":"1.1","description":"d","persist":"data","notes":"mine","installer":{"script":["old"]}}`)
	incoming := []byte(`{"version":"1.2","description":"d","persist":"data","installer":{"script":["new"]}}`)
	merged, conflicts, err := Merge(base, local, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %v", conflicts)
	}
	var obj map[string]any
	if err := json.Unmarshal(merged, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["notes"] != "mine" {
		t.Errorf("local custom notes lost: %v", obj["notes"])
	}
	if obj["version"] != "1.2" {
		t.Errorf("version = %v, want upstream 1.2", obj["version"])
	}
	script := obj["installer"].(map[string]any)["script"].([]any)
	if len(script) != 1 || script[0] != "new" {
		t.Errorf("installer script not updated: %v", script)
	}
}

func TestMergeReportsNonGeneratedConflicts(t *testing.T) {
	base := []byte(`{"version":"1.0","description":"base"}`)
	local := []byte(`{"version":"1.0","description":"local"}`)
	incoming := []byte(`{"version":"1.0","description":"upstream"}`)
	_, conflicts, err := Merge(base, local, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 || conflicts[0] != "description" {
		t.Fatalf("conflicts = %v, want [description]", conflicts)
	}
}

func TestMergeGeneratedConflictPrefersIncoming(t *testing.T) {
	base := []byte(`{"version":"1.0","architecture":{"64bit":{"url":"https://v1","hash":"h1"}}}`)
	local := []byte(`{"version":"1.1","architecture":{"64bit":{"url":"https://v1.1","hash":"h11"}},"notes":"mine"}`)
	incoming := []byte(`{"version":"1.2","architecture":{"64bit":{"url":"https://v2","hash":"h2"}}}`)
	merged, conflicts, err := Merge(base, local, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %v", conflicts)
	}
	var obj map[string]any
	if err := json.Unmarshal(merged, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["version"] != "1.2" || obj["notes"] != "mine" {
		t.Errorf("merged = %s", merged)
	}
	arch := obj["architecture"].(map[string]any)["64bit"].(map[string]any)
	if arch["url"] != "https://v2" || arch["hash"] != "h2" {
		t.Errorf("arch = %v", arch)
	}
}

func TestMergeKeepsLocalVersionWhenUpstreamUnchanged(t *testing.T) {
	base := []byte(`{"version":"1.0","description":"d"}`)
	local := []byte(`{"version":"1.1","description":"d","notes":"mine"}`)
	incoming := []byte(`{"version":"1.0","description":"d2"}`)
	merged, conflicts, err := Merge(base, local, incoming)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("err=%v conflicts=%v", err, conflicts)
	}
	if !strings.Contains(string(merged), `"version": "1.1"`) {
		t.Errorf("local version should be kept: %s", merged)
	}
}

func TestNormalizeSyncMode(t *testing.T) {
	cases := map[string]string{"": SyncModeScriptOnly, "full": SyncModeFull, "FULL": SyncModeFull, "script-only": SyncModeScriptOnly, " Script-Only ": SyncModeScriptOnly}
	for in, want := range cases {
		got, err := NormalizeSyncMode(in)
		if err != nil || got != want {
			t.Errorf("NormalizeSyncMode(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	if _, err := NormalizeSyncMode("bogus"); err == nil {
		t.Error("expected error for unsupported sync mode")
	}
}

func TestSourceSaveLoadSyncMode(t *testing.T) {
	repoDir := t.TempDir()
	raw := []byte(`{"version":"1.0","description":"demo"}`)
	src := NewSource("extras", mustRef(t, "ScoopInstaller/Extras"), "", "bucket/demo.json", raw)
	src.SyncMode = SyncModeFull
	if err := Save(repoDir, "demo", src); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(repoDir, "demo")
	if err != nil || !ok {
		t.Fatalf("Load: ok=%v err=%v", ok, err)
	}
	if got.SyncMode != SyncModeFull {
		t.Errorf("SyncMode = %q", got.SyncMode)
	}
}

func TestHasScriptChanges(t *testing.T) {
	base := []byte(`{"version":"1.0","pre_install":["old"],"autoupdate":{"architecture":{"64bit":{"url":"https://old/$version"}}}}`)
	versionOnly := []byte(`{"version":"1.1","pre_install":["old"],"autoupdate":{"architecture":{"64bit":{"url":"https://old/$version"}}}}`)
	if changed, err := HasScriptChanges(base, versionOnly); err != nil || changed {
		t.Errorf("version-only change reported script change=%v err=%v", changed, err)
	}
	scriptChanged := []byte(`{"version":"1.0","pre_install":["new"],"autoupdate":{"architecture":{"64bit":{"url":"https://old/$version"}}}}`)
	if changed, err := HasScriptChanges(base, scriptChanged); err != nil || !changed {
		t.Errorf("pre_install change reported script change=%v err=%v", changed, err)
	}
	templateChanged := []byte(`{"version":"1.0","pre_install":["old"],"autoupdate":{"architecture":{"64bit":{"url":"https://new/$version"}}}}`)
	if changed, err := HasScriptChanges(base, templateChanged); err != nil || !changed {
		t.Errorf("autoupdate template change reported script change=%v err=%v", changed, err)
	}
}

func TestScriptOnlyMergePreservesGeneratedAndSyncsScript(t *testing.T) {
	base := []byte(`{"version":"0.1.6157","description":"d","architecture":{"64bit":{"url":"https://old/0.1.6157","hash":"h-old"}},"pre_install":["old"],"autoupdate":{"architecture":{"64bit":{"url":"https://old/v$version"}}}}`)
	local := []byte(`{"version":"0.1.6891","description":"d","architecture":{"64bit":{"url":"https://new/0.1.6891","hash":"h-local"}},"pre_install":["old"],"autoupdate":{"architecture":{"64bit":{"url":"https://old/v$version"}}}}`)
	incoming := []byte(`{"version":"0.1.6157","description":"d","architecture":{"64bit":{"url":"https://old/0.1.6157","hash":"h-old"}},"pre_install":["new"],"autoupdate":{"architecture":{"64bit":{"url":"https://new/v$version"}}}}`)
	merged, conflicts, err := MergeWithOptions(base, local, incoming, MergeOptions{ScriptOnly: true})
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("err=%v conflicts=%v", err, conflicts)
	}
	var obj map[string]any
	if err := json.Unmarshal(merged, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["version"] != "0.1.6891" {
		t.Errorf("local version not preserved: %v", obj["version"])
	}
	arch := obj["architecture"].(map[string]any)["64bit"].(map[string]any)
	if arch["url"] != "https://new/0.1.6891" || arch["hash"] != "h-local" {
		t.Errorf("local url/hash not preserved: %v", arch)
	}
	pre := obj["pre_install"].([]any)
	if len(pre) != 1 || pre[0] != "new" {
		t.Errorf("pre_install not synced: %v", pre)
	}
	tmpl := obj["autoupdate"].(map[string]any)["architecture"].(map[string]any)["64bit"].(map[string]any)
	if tmpl["url"] != "https://new/v$version" {
		t.Errorf("autoupdate url template not synced: %v", tmpl)
	}
}

func TestScriptOnlyForcePreservesLocalGenerated(t *testing.T) {
	base := []byte(`{"version":"1.0","pre_install":["old"]}`)
	local := []byte(`{"version":"2.0","pre_install":["mine"]}`)
	incoming := []byte(`{"version":"1.1","pre_install":["upstream"]}`)
	merged, conflicts, err := MergeWithOptions(base, local, incoming, MergeOptions{ScriptOnly: true, Force: true})
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("err=%v conflicts=%v", err, conflicts)
	}
	var obj map[string]any
	if err := json.Unmarshal(merged, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["version"] != "2.0" || obj["pre_install"].([]any)[0] != "upstream" {
		t.Errorf("merged = %s", merged)
	}
}

func TestScriptOnlyMergeKeepsLocalScriptOnConflict(t *testing.T) {
	base := []byte(`{"version":"1.0","description":"base"}`)
	local := []byte(`{"version":"2.0","description":"local"}`)
	incoming := []byte(`{"version":"1.1","description":"upstream"}`)
	_, conflicts, err := MergeWithOptions(base, local, incoming, MergeOptions{ScriptOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 || conflicts[0] != "description" {
		t.Fatalf("conflicts = %v, want [description]", conflicts)
	}
}

func mustRef(t *testing.T, s string) github.RepoRef {
	t.Helper()
	r, err := github.ParseRepoRef(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
