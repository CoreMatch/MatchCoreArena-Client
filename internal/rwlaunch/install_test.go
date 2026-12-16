package rwlaunch

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOriginalDoesNotRequirePinnedBuild(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("RW Linux launcher")
	}
	root := filepath.Join(t.TempDir(), "Rusted Warfare")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := FindInstallation(root); err == nil {
		t.Fatal("accepted a missing launcher")
	}
	script := filepath.Join(root, "rustedWarfareLinux.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n[ \"$#\" -eq 0 ] && pwd\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "game-lib.jar"), []byte("another build"), 0644); err != nil {
		t.Fatal(err)
	}
	i, err := FindInstallation(root)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := i.OriginalCommand()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != root {
		t.Fatalf("stock script did not run in the game directory: %q, %v", out, err)
	}
	for _, dir := range []string{"libs", "assets", "font", "res"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := i.CheckEnhancedRuntime(); err == nil ||
		(runtime.GOARCH == "amd64" && !strings.Contains(err.Error(), "build 176")) {
		t.Fatalf("unexpected enhanced compatibility result: %v", err)
	}
}

func TestInstalledEnhancedRuntime(t *testing.T) {
	root := os.Getenv("RW_TEST_INSTALLATION")
	if root == "" {
		t.Skip("RW_TEST_INSTALLATION does not point to a local game")
	}
	i, err := FindInstallation(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := i.CheckEnhancedRuntime(); err != nil {
		t.Fatal(err)
	}
}
