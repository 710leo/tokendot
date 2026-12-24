// Package agentkit makes the desktop app's command available to coding agents
// and keeps a copy of its Skill in TokenDot's own data directory.
package agentkit

import (
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

//go:embed SKILL.md
var skill string

// mark is in every Skill file this package writes. A file without it is the
// user's own and is left alone.
const mark = "<!-- Installed by TokenDot"

// Guide is the text of the Skill for an agent that has no Skills.
func Guide() string {
	_, body, _ := strings.Cut(strings.TrimPrefix(skill, "---\n"), "\n---\n")
	_, body, _ = strings.Cut(body, "-->\n")
	return strings.TrimSpace(body) + "\n"
}

// ErrForeign: something the user made is in the place of a file to install.
var ErrForeign = errors.New("agentkit: there is already a file that TokenDot did not make")

// An absent row means first launch. An existing empty value means the user
// removed the command, including with versions that predate automatic setup.
// Remember the target or digest so later launches can detect a replacement.
const settingInstalled = "agentkit_installed"

// Command is the installed command.
type Command struct {
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
	OnPath    bool   `json:"on_path"` // a new terminal finds it
	System    bool   `json:"system"`  // managed by the OS package manager
}

// Status is the body of GET /cli.
type Status struct {
	Command   Command `json:"command"`
	SkillPath string  `json:"skill_path"` // empty when only "tokendot guide" is available
	// Hint is the shell line that puts the command on the PATH. It is empty
	// when the command is there already, and on Windows.
	Hint string `json:"hint"`
}

// Options configures a Kit.
type Options struct {
	Home       string // the user's home directory
	DataDir    string // TokenDot data, never an agent configuration directory
	Executable string // this program
	Setting    func(ctx context.Context, key string) (string, bool, error)
	SetSetting func(ctx context.Context, key, value string) error
	// SearchPath is the PATH of a new terminal.
	SearchPath func() string
	Getenv     func(string) string
	windows    bool
}

// Kit manages the command and the local Skill.
type Kit struct{ o Options }

// New returns a Kit.
func New(o Options) *Kit {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	o.windows = o.windows || runtime.GOOS == "windows"
	return &Kit{o}
}

func (k *Kit) binDir() string {
	if k.o.windows {
		// Per-user and on the PATH of every Windows account.
		return filepath.Join(cmp.Or(k.o.Getenv("LOCALAPPDATA"), filepath.Join(k.o.Home, "AppData", "Local")), "Microsoft", "WindowsApps")
	}
	return filepath.Join(k.o.Home, ".local", "bin")
}

func (k *Kit) command() string {
	if k.o.windows {
		return filepath.Join(k.binDir(), "tokendot.cmd")
	}
	return filepath.Join(k.binDir(), "tokendot")
}

// commandFiles lists the files that make up the command. On Windows the second
// one is for Git Bash, which Claude Code uses there and which does not run
// .cmd files.
func (k *Kit) commandFiles() []string {
	p := k.command()
	if k.o.windows {
		return []string{p, strings.TrimSuffix(p, ".cmd")}
	}
	return []string{p}
}

func (k *Kit) skillPath() string {
	return filepath.Join(k.o.DataDir, "skills", "tokendot", "SKILL.md")
}

// The Linux packages already put the core on the system PATH. There is
// nothing to install or remove in the user's home in this case.
func (k *Kit) systemCommand() bool {
	return !k.o.windows && k.o.Executable == "/usr/bin/tokendot"
}

// Status reports what is installed.
func (k *Kit) Status(ctx context.Context) (Status, error) {
	st := Status{Command: Command{Path: k.command()}}
	if k.systemCommand() {
		st.Command = Command{Path: k.o.Executable, Installed: true, System: true}
	} else {
		was, _, err := k.o.Setting(ctx, settingInstalled)
		if err != nil {
			return Status{}, err
		}
		complete, err := k.checkCommand(was)
		st.Command.Installed = complete && err == nil && (was == "link" || was == "link:"+k.o.Executable || strings.HasPrefix(was, "copy"))
	}
	if text, err := k.readSkill(); err == nil && text == skill {
		st.SkillPath = k.skillPath()
	}
	dir := filepath.Dir(st.Command.Path)
	st.Command.OnPath = slices.ContainsFunc(filepath.SplitList(k.o.SearchPath()), func(d string) bool {
		if k.o.windows {
			return strings.EqualFold(filepath.Clean(d), dir)
		}
		return filepath.Clean(d) == dir
	})
	if !st.Command.OnPath && !k.o.windows && !st.Command.System {
		st.Hint = `export PATH="$HOME/.local/bin:$PATH"`
	}
	return st, nil
}

// Refresh runs on desktop launch. A conflict in one place should not prevent
// the other from working. Never write into an agent's own Skill directories.
func (k *Kit) Refresh(ctx context.Context) error {
	return errors.Join(k.refreshSkill(), k.ensureCommand(ctx, false))
}

// Only offer or update an ordinary Skill file that TokenDot wrote.
func (k *Kit) readSkill() (string, error) {
	p := k.skillPath()
	info, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s", ErrForeign, p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	if !strings.Contains(string(b), mark) {
		return "", fmt.Errorf("%w: %s", ErrForeign, p)
	}
	return string(b), nil
}

func (k *Kit) refreshSkill() error {
	text, err := k.readSkill()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if text == skill {
		return nil
	}
	p := k.skillPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return replaceFile(p, strings.NewReader(skill), 0o644)
}

// Install restores a command the user removed.
func (k *Kit) Install(ctx context.Context) (Status, error) {
	if err := k.ensureCommand(ctx, true); err != nil {
		return Status{}, err
	}
	return k.Status(ctx)
}

func (k *Kit) ensureCommand(ctx context.Context, restore bool) error {
	if k.systemCommand() {
		return nil
	}
	was, known, err := k.o.Setting(ctx, settingInstalled)
	if err != nil || (!restore && known && was == "") {
		return err
	}
	complete, err := k.checkCommand(was)
	if err != nil || (!restore && known && !complete) {
		// A missing file from a previous installation stays missing.
		return err
	}
	if complete && was == "link:"+k.o.Executable {
		return nil
	}
	if err := os.MkdirAll(k.binDir(), 0o755); err != nil {
		return err
	}
	installed, err := k.writeCommand(complete)
	if err != nil {
		return err
	}
	return k.o.SetSetting(ctx, settingInstalled, installed)
}

// checkCommand checks both Windows launchers before changing either one.
// Older installations recorded just "link" or "copy", without a target.
func (k *Kit) checkCommand(was string) (complete bool, err error) {
	mode, target, _ := strings.Cut(was, ":")
	complete = true
	for i, p := range k.commandFiles() {
		fi, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			complete = false
			continue
		}
		if err != nil {
			return false, err
		}
		switch {
		case mode == "link" && k.o.windows && fi.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err == nil && string(b) == launcher(cmp.Or(target, k.o.Executable), i) {
				continue
			}
		case mode == "link" && !k.o.windows && fi.Mode()&os.ModeSymlink != 0:
			if to, err := os.Readlink(p); err == nil && to == cmp.Or(target, k.o.Executable) {
				continue
			}
		case mode == "copy" && fi.Mode().IsRegular():
			if target == "" {
				target, err = digest(k.o.Executable)
				if err != nil {
					return false, err
				}
			}
			if sum, err := digest(p); err == nil && sum == target {
				continue
			}
		}
		return false, fmt.Errorf("%w: %s", ErrForeign, p)
	}
	return complete, nil
}

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

func launcher(exe string, index int) string {
	if index == 0 {
		return "@\"" + exe + "\" %*\r\n"
	}
	return "#!/bin/sh\nexec \"" + filepath.ToSlash(exe) + "\" \"$@\"\n"
}

func (k *Kit) writeCommand(replace bool) (string, error) {
	p := k.command()
	exe := k.o.Executable
	switch {
	case k.o.windows:
		// Links need a privilege on Windows.
		for i, path := range k.commandFiles() {
			if err := replaceFile(path, strings.NewReader(launcher(exe, i)), 0o755); err != nil {
				return "", err
			}
		}
	case k.o.Getenv("APPIMAGE") != "" || strings.Contains(exe, "/AppTranslocation/"):
		// A link to a temporary mount would break as soon as the app quits.
		f, err := os.Open(exe)
		if err != nil {
			return "", err
		}
		defer f.Close()
		h := sha256.New()
		if err := replaceFile(p, io.TeeReader(f, h), 0o755); err != nil {
			return "", err
		}
		return fmt.Sprintf("copy:%x", h.Sum(nil)), nil
	default:
		if !replace {
			return "link:" + exe, os.Symlink(exe, p)
		}
		// The app moved. Replace the old link atomically.
		tmp, err := os.MkdirTemp(k.binDir(), ".tokendot-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(tmp)
		link := filepath.Join(tmp, "tokendot")
		if err := os.Symlink(exe, link); err != nil {
			return "", err
		}
		defer os.Remove(link)
		return "link:" + exe, os.Rename(link, p)
	}
	return "link:" + exe, nil
}

// replaceFile creates a private temporary file so a preexisting .new file
// or link cannot be truncated.
func replaceFile(path string, r io.Reader, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tokendot-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, r)
	if err := errors.Join(err, f.Chmod(perm), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Uninstall opts out of automatic setup. The Skill belongs to the app's
// data and stays there, available even without the terminal shortcut.
func (k *Kit) Uninstall(ctx context.Context) (Status, error) {
	if k.systemCommand() {
		return k.Status(ctx)
	}
	was, _, err := k.o.Setting(ctx, settingInstalled)
	if err != nil {
		return Status{}, err
	}
	if was != "" {
		if _, err := k.checkCommand(was); err != nil {
			return Status{}, err
		}
		for _, f := range k.commandFiles() {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return Status{}, err
			}
		}
	}
	if err := k.o.SetSetting(ctx, settingInstalled, ""); err != nil {
		return Status{}, err
	}
	return k.Status(ctx)
}
