package rwlaunch

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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

func TestEnhancedEnvironmentIgnoresJVMAndLoaderOverrides(t *testing.T) {
	parent := []string{"DISPLAY=:1", "HOME=/home/player", "JAVA_TOOL_OPTIONS=-Djavax.net.ssl.trustStore=/other",
		"_JAVA_OPTIONS=-javaagent:other.jar", "JDK_JAVA_OPTIONS=other", "LD_LIBRARY_PATH=/other",
		"LD_PRELOAD=other.so", "LD_AUDIT=other.so"}
	want := []string{"DISPLAY=:1", "HOME=/home/player", "LD_LIBRARY_PATH=."}
	if got := enhancedEnvironment(parent); !slices.Equal(got, want) {
		t.Fatalf("unexpected game environment: %v", got)
	}
}

func TestEnhancedCommandStartsPackagedAgent(t *testing.T) {
	root, adapter := os.Getenv("RW_TEST_INSTALLATION"), os.Getenv("RW_TEST_ADAPTER")
	if root == "" || adapter == "" {
		t.Skip("set RW_TEST_INSTALLATION to a disposable game copy and RW_TEST_ADAPTER to the packaged agent")
	}
	i, err := FindInstallation(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := i.enhancedCommand(filepath.Join(t.TempDir(), adapterName)); err == nil {
		t.Fatal("missing adapter was accepted")
	}
	cmd, err := i.enhancedCommand(adapter)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != root || cmd.Path != filepath.Join(root, "jvm-linux", "bin", "java") ||
		!slices.Contains(cmd.Args, "com.corrodinggames.rts.java.Main") {
		t.Fatal("enhanced launch did not use the bundled JVM and native main")
	}
	launch, err := startEnhanced(context.Background(), cmd, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = launch.channel.Close()
		_ = cmd.Process.Kill()
		_ = launch.Wait()
	})
}
