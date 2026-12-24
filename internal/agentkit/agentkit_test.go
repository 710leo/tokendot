package agentkit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var ctx = context.Background()

func newKit(t *testing.T, env map[string]string) (*Kit, string) {
	t.Helper()
	home := t.TempDir()
	exe := filepath.Join(home, "App", "tokendot")
	put(t, exe, "program 1")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{}
	return New(Options{Home: home, DataDir: filepath.Join(home, "TokenDot data"), Executable: exe, Getenv: func(k string) string { return env[k] },
		Setting:    func(_ context.Context, k string) (string, bool, error) { v, ok := settings[k]; return v, ok, nil },
		SetSetting: func(_ context.Context, k, v string) error { settings[k] = v; return nil },
		SearchPath: func() string { return "/usr/bin" + string(os.PathListSeparator) + env["extra"] }}), home
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// eachSystem runs a test with the way of installing of Windows, which works
// everywhere, and with that of the other systems, which needs links.
func eachSystem(t *testing.T, test func(t *testing.T, windows bool)) {
	t.Run("windows", func(t *testing.T) { test(t, true) })
	if runtime.GOOS != "windows" {
		t.Run("unix", func(t *testing.T) { test(t, false) })
	}
}

func TestDesktopSetup(t *testing.T) {
	eachSystem(t, func(t *testing.T, windows bool) {
		env := map[string]string{}
		k, home := newKit(t, env)
		k.o.windows = windows
		if st, err := k.Status(ctx); err != nil || st.Command.Installed || st.SkillPath != "" {
			t.Fatalf("before launch: %+v, %v", st, err)
		}
		if err := k.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		st, err := k.Status(ctx)
		if err != nil || !st.Command.Installed || st.Command.OnPath || (st.Hint == "") != windows {
			t.Fatalf("first launch: %+v, %v", st, err)
		}
		if !strings.HasPrefix(st.SkillPath, k.o.DataDir+string(os.PathSeparator)) || read(t, st.SkillPath) != skill {
			t.Errorf("wrong Skill: %q", st.SkillPath)
		}
		for _, dir := range []string{".claude", ".agents", ".codex"} {
			if _, err := os.Stat(filepath.Join(home, dir, "skills")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("wrote into %s", dir)
			}
		}
		// A move and an update. The previous executable is gone.
		if err := os.Remove(k.o.Executable); err != nil {
			t.Fatal(err)
		}
		k.o.Executable = filepath.Join(home, "Moved App", "tokendot")
		put(t, k.o.Executable, "program 2")
		env["extra"] = k.binDir()
		put(t, st.SkillPath, mark+" -->old")
		if err := k.Refresh(ctx); err != nil || read(t, st.SkillPath) != skill {
			t.Fatalf("refresh: %v", err)
		}
		st, err = k.Status(ctx)
		if err != nil || !st.Command.Installed || !st.Command.OnPath || st.Hint != "" {
			t.Fatalf("after update: %+v, %v", st, err)
		}
		if windows {
			if !strings.Contains(read(t, st.Command.Path), k.o.Executable) {
				t.Error("launcher did not follow the app")
			}
		} else if to, _ := os.Readlink(st.Command.Path); to != k.o.Executable {
			t.Errorf("link to %q", to)
		}
		// What the user deleted stays deleted, even an individual launcher.
		files := k.commandFiles()
		if err := os.Remove(files[len(files)-1]); err != nil {
			t.Fatal(err)
		}
		if err := k.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if st, _ := k.Status(ctx); st.Command.Installed {
			t.Error("a deleted command came back")
		}
		if st, err := k.Install(ctx); err != nil || !st.Command.Installed {
			t.Fatalf("restore: %+v, %v", st, err)
		}
		st, err = k.Uninstall(ctx)
		if err != nil || st.Command.Installed || read(t, st.SkillPath) != skill {
			t.Fatalf("removed: %+v, %v", st, err)
		}
		if err := k.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if st, _ := k.Status(ctx); st.Command.Installed {
			t.Error("a removed command came back")
		}
		if st, err := k.Install(ctx); err != nil || !st.Command.Installed {
			t.Fatalf("restore after opt-out: %+v, %v", st, err)
		}
	})
}

func TestSkillConflict(t *testing.T) {
	k, _ := newKit(t, nil)
	put(t, k.skillPath(), "mine")
	if err := k.Refresh(ctx); !errors.Is(err, ErrForeign) {
		t.Fatalf("refresh: %v", err)
	}
	st, err := k.Status(ctx)
	if err != nil || !st.Command.Installed || st.SkillPath != "" || read(t, k.skillPath()) != "mine" {
		t.Errorf("foreign Skill must not be offered or block the command: %+v, %v", st, err)
	}
}

func TestSystemCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux packages")
	}
	k, _ := newKit(t, nil)
	k.o.Executable = "/usr/bin/tokendot"
	if err := k.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := k.Uninstall(ctx)
	if err != nil || !st.Command.System || !st.Command.Installed || !st.Command.OnPath || st.Command.Path != k.o.Executable || st.SkillPath == "" {
		t.Fatalf("system command: %+v, %v", st, err)
	}
	if _, err := os.Lstat(k.command()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("created a redundant command: %v", err)
	}
}

func TestReplacedCommand(t *testing.T) {
	eachSystem(t, func(t *testing.T, windows bool) {
		k, home := newKit(t, nil)
		k.o.windows = windows
		if err := k.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		p := k.command()
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if windows {
			put(t, p, "mine")
		} else {
			other := filepath.Join(home, "other", "tokendot")
			put(t, other, "mine")
			if err := os.Symlink(other, p); err != nil {
				t.Fatal(err)
			}
		}
		if err := k.Refresh(ctx); !errors.Is(err, ErrForeign) {
			t.Errorf("refresh: %v", err)
		}
		if _, err := k.Uninstall(ctx); !errors.Is(err, ErrForeign) {
			t.Errorf("uninstall: %v", err)
		}
		if st, _ := k.Status(ctx); st.Command.Installed || read(t, p) != "mine" {
			t.Errorf("took over a replacement: %+v", st)
		}
	})
}

func TestInstallLeavesTheUsersFilesAlone(t *testing.T) {
	eachSystem(t, testInstallLeavesTheUsersFilesAlone)
}

func testInstallLeavesTheUsersFilesAlone(t *testing.T, windows bool) {
	for i := 0; ; i++ {
		k, _ := newKit(t, nil)
		k.o.windows = windows
		places := k.commandFiles()
		if i == len(places) {
			return
		}
		path := places[i]
		put(t, path, "mine")
		if err := k.Refresh(ctx); !errors.Is(err, ErrForeign) || read(t, k.skillPath()) != skill {
			t.Errorf("start with an existing command: %v", err)
		}
		if _, err := k.Install(ctx); !errors.Is(err, ErrForeign) || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: %v", path, err)
		}
		// Nothing was written next to it either.
		for _, p := range places {
			if _, err := os.Stat(p); p != path && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s was written: %v", p, err)
			}
		}
		if _, err := k.Uninstall(ctx); err != nil {
			t.Error(err)
		}
		if got := read(t, path); got != "mine" {
			t.Errorf("%s now holds %q", path, got)
		}
	}
}

func TestAppImageIsCopied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("AppImages are for Linux")
	}
	k, home := newKit(t, map[string]string{"APPIMAGE": "/x.AppImage"})
	st, err := k.Install(ctx)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(home, "App", "tokendot"), "program 2")
	if got := read(t, st.Command.Path); got != "program 1" {
		t.Errorf("copy = %q", got)
	}
	if err := k.Refresh(ctx); err != nil || read(t, st.Command.Path) != "program 2" {
		t.Errorf("the copy was not refreshed: %v", err)
	}
	put(t, st.Command.Path, "mine")
	if err := k.Refresh(ctx); !errors.Is(err, ErrForeign) || read(t, st.Command.Path) != "mine" {
		t.Errorf("replaced copy: %v", err)
	}
}

func TestWindowsShims(t *testing.T) {
	k, home := newKit(t, nil)
	k.o.windows = true
	st, err := k.Install(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(st.Command.Path, "tokendot.cmd") || !strings.Contains(read(t, st.Command.Path), filepath.Join(home, "App", "tokendot")+`" %*`) {
		t.Errorf("%s: %s", st.Command.Path, read(t, st.Command.Path))
	}
	if _, err := k.Uninstall(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := os.ReadDir(filepath.Dir(st.Command.Path)); len(list) != 0 {
		t.Errorf("left behind: %v", list)
	}
}

func TestGuide(t *testing.T) {
	g := Guide()
	if !strings.HasPrefix(g, "# TokenDot\n") || strings.Contains(g, "description:") {
		t.Errorf("guide starts with %q", g[:60])
	}
}
