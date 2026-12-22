package execx

import (
	"os"
	"testing"
)

func TestRunnerEnvOverridesChildEnvironment(t *testing.T) {
	if os.Getenv("SPCLI_EXECX_ENV_CHILD") == "1" {
		if os.Getenv("SCOOP") != "configured-root" || os.Getenv("SPCLI_KEEP_ENV") != "keep" {
			t.Fatal("child environment mismatch")
		}
		return
	}
	t.Setenv("SCOOP", "other-root")
	t.Setenv("SPCLI_KEEP_ENV", "keep")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{Env: []string{"SCOOP=configured-root", "SPCLI_EXECX_ENV_CHILD=1"}}
	if out, err := r.Run(exe, "-test.run=^TestRunnerEnvOverridesChildEnvironment$"); err != nil {
		t.Fatalf("run child: %v %s", err, out)
	}
	if os.Getenv("SCOOP") != "other-root" {
		t.Error("parent environment changed")
	}
}
