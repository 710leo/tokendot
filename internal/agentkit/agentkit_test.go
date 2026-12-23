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
	return New(Options{Home: home, Executable: exe, Getenv: func(k string) string { return env[k] },
		Setting:    func(_ context.Context, k string) (string, bool, error) { v, ok := settings[k]; return v, ok, nil },
		SetSetting: func(_ context.Context, k, v string) error { settings[k] = v; return nil },
		SearchPath: func() string { return "/usr/bin:" + env["extra"] }}), home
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

func TestInstallAndUninstall(t *testing.T) { eachSystem(t, testInstallAndUninstall) }

func testInstallAndUninstall(t *testing.T, windows bool) {
	k, home := newKit(t, nil)
	k.o.windows = windows
	if err := k.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := k.Status(ctx); err != nil || st.Installed || st.Command.Installed || (st.Hint == "") != windows {
		t.Fatalf("before: %+v, %v", st, err)
	}
	st, err := k.Install(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || !st.Skills[0].Installed {
		t.Errorf("after: %+v", st)
	}
	// Codex is not used here, so nothing is written for it.
	if _, err := os.Stat(filepath.Join(home, ".agents")); !errors.Is(err, os.ErrNotExist) || st.Skills[1].Found {
		t.Errorf("wrote a Skill for an agent that is not there: %v", err)
	}
	if to, _ := os.Readlink(st.Command.Path); !windows && to != filepath.Join(home, "App", "tokendot") {
		t.Errorf("link to %q", to)
	}
	// Installing again, and an update that changed the Skill.
	put(t, st.Skills[0].Path, mark+" -->old")
	if err := k.Refresh(ctx); err != nil || read(t, st.Skills[0].Path) != skill {
		t.Errorf("the Skill was not refreshed: %v", err)
	}
	if _, err := k.Install(ctx); err != nil {
		t.Error(err)
	}
	// What the user deleted stays deleted.
	if err := os.Remove(st.Command.Path); err != nil {
		t.Fatal(err)
	}
	if err := k.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := k.Status(ctx); st.Command.Installed {
		t.Error("a deleted command came back")
	}
	st, err = k.Uninstall(ctx)
	if err != nil || st.Command.Installed || st.Skills[0].Installed {
		t.Errorf("after uninstalling: %+v, %v", st, err)
	}
	if _, err := os.Stat(filepath.Dir(st.Skills[0].Path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the Skill's folder is still there: %v", err)
	}
}

func TestInstallLeavesTheUsersFilesAlone(t *testing.T) {
	eachSystem(t, testInstallLeavesTheUsersFilesAlone)
}

func testInstallLeavesTheUsersFilesAlone(t *testing.T, windows bool) {
	for i := 0; ; i++ {
		k, _ := newKit(t, nil)
		k.o.windows = windows
		places := append(k.commandFiles(), k.skills()[0].Path)
		if i == len(places) {
			return
		}
		path := places[i]
		put(t, path, "mine")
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
