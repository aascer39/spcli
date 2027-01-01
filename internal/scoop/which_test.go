package scoop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func whichFixture(t *testing.T) (root, global, userShims, globalShims string) {
	t.Helper()
	isolateScoopEnv(t)
	root = t.TempDir()
	global = t.TempDir()
	t.Setenv("SCOOP_GLOBAL", global)
	userShims = filepath.Join(root, "shims")
	globalShims = filepath.Join(global, "shims")
	if err := os.MkdirAll(userShims, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(globalShims, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, global, userShims, globalShims
}

func BenchmarkWhichPathLookup(b *testing.B) {
	dir := b.TempDir()
	b.Setenv("PATH", dir)
	b.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")
	for i := range 1500 {
		writeFile(b, filepath.Join(dir, fmt.Sprintf("tool-%04d.exe", i)), "")
	}
	want := filepath.Join(dir, "zz-target.exe")
	writeFile(b, want, "")
	b.ReportAllocs()
	for b.Loop() {
		if path, ok := findCommandOnPath("zz-target"); !ok || path != want {
			b.Fatalf("PATH lookup = %q, %v, want %q", path, ok, want)
		}
	}
}

func TestWhichExplicitShellShim(t *testing.T) {
	root, _, shims, _ := whichFixture(t)
	target := filepath.Join(root, "apps", "tool", "current", "tool.cmd")
	writeFile(t, target, "@echo off")
	shim := filepath.Join(shims, "tool")
	writeFile(t, shim, "#!/bin/sh\r\n# "+target+"\r\nexit 1\r\n")
	s := &Scoop{Root: root}
	got, err := s.Which(shim)
	if err != nil || got.Path != target || got.Shim != shim || got.Kind != "shim" {
		t.Fatalf("Which = %+v, %v; want shell shim targeting %s", got, err, target)
	}
	writeFile(t, shim, "#!/bin/sh\nexit 1\n# "+target+"\n")
	if _, err = s.Which(shim); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("Which with only a body comment returned %v", err)
	}
}

func TestWhichShimFormatsAndCase(t *testing.T) {
	root, _, userShims, globalShims := whichFixture(t)
	targetDir := filepath.Join(root, "apps", "My App 中文", "current")
	target := filepath.Join(targetDir, "app.exe")
	writeFile(t, target, "binary")

	writeFile(t, filepath.Join(userShims, "foo.exe"), "shim exe")
	writeFile(t, filepath.Join(userShims, "foo.shim"), "\xef\xbb\xbfpath = \""+target+"\"\nargs = --flag\n")
	writeFile(t, filepath.Join(userShims, "bar.cmd"), "@rem "+target+"\r\n@\""+target+"\" %*\r\n")
	ps1Target := filepath.Join(targetDir, "tool.ps1")
	writeFile(t, ps1Target, "Write-Output hi")
	writeFile(t, filepath.Join(userShims, "baz.ps1"), "# "+ps1Target+"\r\n$path = \""+ps1Target+"\"\r\n")
	writeFile(t, filepath.Join(userShims, "baz.cmd"), "@rem "+filepath.Join(targetDir, "wrong.exe")+"\r\n")
	writeFile(t, filepath.Join(userShims, "qux.cmd"), "@rem \""+target+"\"\r\n")
	writeFile(t, filepath.Join(userShims, "scoop-alias.ps1"), "# alias")
	globalTarget := filepath.Join(targetDir, "global.exe")
	writeFile(t, globalTarget, "binary")
	writeFile(t, filepath.Join(globalShims, "gapp.exe"), "shim exe")
	writeFile(t, filepath.Join(globalShims, "gapp.shim"), "path = \""+globalTarget+"\"\n")

	t.Setenv("PATH", strings.Join([]string{userShims, globalShims}, string(os.PathListSeparator)))
	s := &Scoop{Root: root}

	cases := []struct {
		cmd  string
		path string
		shim string
		kind string
	}{
		{"foo", target, filepath.Join(userShims, "foo.shim"), "shim"},
		{"FOO", target, filepath.Join(userShims, "foo.shim"), "shim"},
		{"bar", target, filepath.Join(userShims, "bar.cmd"), "shim"},
		{"baz", ps1Target, filepath.Join(userShims, "baz.ps1"), "shim"},
		{"qux", target, filepath.Join(userShims, "qux.cmd"), "shim"},
		{"gapp", globalTarget, filepath.Join(globalShims, "gapp.shim"), "shim"},
		{"scoop-alias", filepath.Join(userShims, "scoop-alias.ps1"), filepath.Join(userShims, "scoop-alias.ps1"), "alias"},
	}
	for _, tc := range cases {
		got, err := s.Which(tc.cmd)
		if err != nil {
			t.Errorf("Which(%q) error: %v", tc.cmd, err)
			continue
		}
		if got.Path != tc.path || got.Shim != tc.shim || got.Kind != tc.kind {
			t.Errorf("Which(%q) = %+v, want path=%q shim=%q kind=%q", tc.cmd, got, tc.path, tc.shim, tc.kind)
		}
	}
}

func TestWhichPathOrderShadowingAndUserGlobal(t *testing.T) {
	root, _, userShims, globalShims := whichFixture(t)
	plainDir := t.TempDir()
	targetDir := t.TempDir()
	localTarget := filepath.Join(targetDir, "local.exe")
	globalTarget := filepath.Join(targetDir, "global.exe")
	plainTarget := filepath.Join(plainDir, "shadow.exe")
	writeFile(t, localTarget, "local")
	writeFile(t, globalTarget, "global")
	writeFile(t, plainTarget, "plain")

	writeFile(t, filepath.Join(userShims, "same.exe"), "shim")
	writeFile(t, filepath.Join(userShims, "same.shim"), "path = \""+localTarget+"\"\n")
	writeFile(t, filepath.Join(globalShims, "same.exe"), "shim")
	writeFile(t, filepath.Join(globalShims, "same.shim"), "path = \""+globalTarget+"\"\n")
	writeFile(t, filepath.Join(userShims, "shadow.exe"), "shim")
	writeFile(t, filepath.Join(userShims, "shadow.shim"), "path = \""+localTarget+"\"\n")

	s := &Scoop{Root: root}

	t.Setenv("PATH", strings.Join([]string{userShims, globalShims}, string(os.PathListSeparator)))
	got, err := s.Which("same")
	if err != nil || got.Path != localTarget || got.Kind != "shim" {
		t.Errorf("user first same = %+v, err=%v", got, err)
	}

	t.Setenv("PATH", strings.Join([]string{globalShims, userShims}, string(os.PathListSeparator)))
	got, err = s.Which("same")
	if err != nil || got.Path != globalTarget || got.Kind != "shim" {
		t.Errorf("global first same = %+v, err=%v", got, err)
	}

	// A plain executable earlier in PATH shadows the Scoop shim.
	t.Setenv("PATH", strings.Join([]string{plainDir, userShims, globalShims}, string(os.PathListSeparator)))
	got, err = s.Which("shadow")
	if err != nil || got.Path != plainTarget || got.Kind != "executable" || got.Shim != "" {
		t.Errorf("shadowed = %+v, err=%v, want plain executable %q", got, err, plainTarget)
	}
}

func TestWhichExplicitExtensionPriorityAndCase(t *testing.T) {
	isolateScoopEnv(t)
	bin := t.TempDir()
	want := filepath.Join(bin, "tool.exe")
	writeFile(t, want, "binary")
	writeFile(t, want+".ps1", "script")
	t.Setenv("PATH", bin)
	s := &Scoop{Root: t.TempDir()}

	for _, command := range []string{"tool.exe", "TOOL.EXE"} {
		got, err := s.Which(command)
		if err != nil {
			t.Fatalf("Which(%q) error: %v", command, err)
		}
		if got.Path != want || got.Kind != "executable" {
			t.Errorf("Which(%q) = %+v, want executable %q", command, got, want)
		}
	}
}

func TestWhichRejectsUnrelatedQuotedText(t *testing.T) {
	root, _, userShims, _ := whichFixture(t)
	target := filepath.Join(t.TempDir(), "real.exe")
	writeFile(t, target, "binary")
	writeFile(t, filepath.Join(userShims, "args.exe"), "shim")
	writeFile(t, filepath.Join(userShims, "args.shim"), `args = "`+target+`"`+"\n")
	writeFile(t, filepath.Join(userShims, "custom.ps1"), `Write-Output "`+target+`"`+"\n")
	writeFile(t, filepath.Join(userShims, "custom.cmd"), "@echo off\r\n@rem "+target+"\r\n")
	t.Setenv("PATH", userShims)
	s := &Scoop{Root: root}

	for _, name := range []string{"args", "custom"} {
		if _, err := s.Which(name); !errors.Is(err, ErrCommandNotFound) {
			t.Errorf("Which(%s) err = %v, want ErrCommandNotFound", name, err)
		}
	}
}

func TestWhichBrokenAndMissing(t *testing.T) {
	root, _, userShims, _ := whichFixture(t)
	target := filepath.Join(t.TempDir(), "ok.exe")
	writeFile(t, target, "binary")
	writeFile(t, filepath.Join(userShims, "noshim.exe"), "shim")
	writeFile(t, filepath.Join(userShims, "gone.exe"), "shim")
	writeFile(t, filepath.Join(userShims, "gone.shim"), "path = \""+filepath.Join(t.TempDir(), "missing.exe")+"\"\n")
	writeFile(t, filepath.Join(userShims, "corrupt.exe"), "shim")
	writeFile(t, filepath.Join(userShims, "corrupt.shim"), "")
	writeFile(t, filepath.Join(userShims, "quoted.cmd"), "@\"unterminated\r\n")

	t.Setenv("PATH", userShims)
	s := &Scoop{Root: root}

	if _, err := s.Which("absent"); !errors.Is(err, ErrCommandNotFound) {
		t.Errorf("Which(absent) err = %v, want ErrCommandNotFound", err)
	}
	for _, name := range []string{"noshim", "gone", "corrupt", "quoted"} {
		_, err := s.Which(name)
		if !errors.Is(err, ErrCommandNotFound) {
			t.Errorf("Which(%s) err = %v, want ErrCommandNotFound", name, err)
			continue
		}
		if !strings.Contains(err.Error(), name) && !strings.Contains(err.Error(), "shim") {
			t.Errorf("Which(%s) error lacks diagnostic reason: %v", name, err)
		}
	}
}
