package agentkit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

func TestInstallAndUninstall(t *testing.T) {
	k, home := newKit(t, nil)
	if err := k.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := k.Status(ctx); err != nil || st.Installed || st.Command.Installed || st.Hint == "" {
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
	if to, _ := os.Readlink(st.Command.Path); to != filepath.Join(home, "App", "tokendot") {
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
	for _, path := range []string{".local/bin/tokendot", ".claude/skills/tokendot/SKILL.md"} {
		k, home := newKit(t, nil)
		put(t, filepath.Join(home, path), "mine")
		if _, err := k.Install(ctx); !errors.Is(err, ErrForeign) {
			t.Errorf("%s: %v", path, err)
		}
		if _, err := k.Uninstall(ctx); err != nil {
			t.Error(err)
		}
		if got := read(t, filepath.Join(home, path)); got != "mine" {
			t.Errorf("%s now holds %q", path, got)
		}
	}
}

func TestAppImageIsCopied(t *testing.T) {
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
