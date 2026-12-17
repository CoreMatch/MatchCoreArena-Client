package rwlaunch

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"MatchCoreArena-Client/internal/models"
)

const adapterName = "rw-mod-injector.jar"

// BundledAdapter locates the release artifact independently of the working
// directory and the user-selected game installation.
func BundledAdapter() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", errors.New("cannot locate the Arena RW adapter")
	}
	return filepath.Join(filepath.Dir(exe), adapterName), nil
}

func (i Installation) enhancedCommand(adapter string) (*exec.Cmd, error) {
	return i.adapterCommand(adapter, "arena-enhanced")
}

func (i Installation) adapterCommand(adapter, options string) (*exec.Cmd, error) {
	if err := i.CheckEnhancedRuntime(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(adapter) || strings.Contains(adapter, "=") || !validAdapter(adapter) {
		return nil, errors.New("Arena RW adapter missing or incompatible; reinstall Arena or launch Original")
	}
	cmd := exec.Command(filepath.Join(i.root, "jvm-linux", "bin", "java"),
		"-Dfile.encoding=UTF-8", "-Djava.library.path=.",
		"-javaagent:"+adapter+"="+options,
		"-cp", "game-lib.jar:libs/*", "com.corrodinggames.rts.java.Main", "-nologfile")
	cmd.Dir = i.root
	cmd.Env = enhancedEnvironment(cmd.Environ())
	return cmd, nil
}

func enhancedEnvironment(parent []string) []string {
	env := make([]string, 0, len(parent)+1)
	for _, entry := range parent {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "_JAVA_OPTIONS", "JAVA_TOOL_OPTIONS", "JDK_JAVA_OPTIONS",
			"LD_PRELOAD", "LD_LIBRARY_PATH", "LD_AUDIT":
			continue
		}
		env = append(env, entry)
	}
	return append(env, "LD_LIBRARY_PATH=.")
}

func validAdapter(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return false
	}
	jar, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer jar.Close()
	manifest, err := jar.Open("META-INF/MANIFEST.MF")
	if err != nil {
		return false
	}
	defer manifest.Close()
	data, err := io.ReadAll(io.LimitReader(manifest, 4097))
	if err != nil || len(data) > 4096 {
		return false
	}
	main, _, _ := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n\n")
	for _, field := range strings.Split(main, "\n") {
		if field == "Premain-Class: com.corematch.rwmodinjector.InjectorAgent" {
			for _, file := range jar.File {
				if file.Name == "com/corematch/rwmodinjector/ArenaRuntime.class" {
					return true
				}
			}
		}
	}
	return false
}

// StartEnhanced starts the pinned JVM and serves its private channel using
// the launch's pinned login. An established game is not killed on logout.
func (i Installation) StartEnhanced(session context.Context, adapter string,
	list func(context.Context) (*models.RWLobbySnapshot, error),
	approve func(context.Context, string, string, string, models.RWLobby, string) error,
	binding *BindingFlow,
) (*GameProcess, error) {
	if session.Err() != nil || list == nil || approve == nil {
		return nil, errors.New("enhanced RW launch requires the current Arena session")
	}
	cmd, err := i.enhancedCommand(adapter)
	if err != nil {
		return nil, err
	}
	process, err := startEnhanced(session, cmd, func() bool { return session.Err() == nil })
	if err != nil {
		return nil, err
	}
	if binding != nil {
		process.binding = binding.observe
	}
	go func() { _ = process.serveChannel(list, approve) }()
	return process.GameProcess, nil
}
