// Package agentkit gives the user's coding agents access to TokenDot: it puts
// the tokendot command where a terminal finds it and installs the Skill that
// explains the command to Claude Code and Codex.
package agentkit

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/710leo/tokendot/internal/model"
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

// settingInstalled remembers in the database how the command was installed,
// "link" or "copy", and that updates should refresh it. A development copy
// with a database of its own therefore never touches what the app installed.
const settingInstalled = "agentkit_installed"

const (
	modeLink = "link"
	modeCopy = "copy"
)

// Command is the installed command.
type Command struct {
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
	OnPath    bool   `json:"on_path"` // a new terminal finds it
}

// Skill is the Skill file of one agent.
type Skill struct {
	Agent     string `json:"agent"`
	Path      string `json:"path"`
	Found     bool   `json:"found"` // the agent is used on this machine
	Installed bool   `json:"installed"`
}

// Status is the body of GET /cli.
type Status struct {
	Installed bool    `json:"installed"`
	Command   Command `json:"command"`
	Skills    []Skill `json:"skills"`
	// Hint is the shell line that puts the command on the PATH. It is empty
	// when the command is there already, and on Windows.
	Hint string `json:"hint"`
}

// Options configures a Kit.
type Options struct {
	Home       string // the user's home directory
	Executable string // this program
	Setting    func(ctx context.Context, key string) (string, bool, error)
	SetSetting func(ctx context.Context, key, value string) error
	// SearchPath is the PATH of a new terminal.
	SearchPath func() string
	Getenv     func(string) string
	Logger     *slog.Logger
	windows    bool
}

// Kit installs and removes the command and the Skill.
type Kit struct{ o Options }

// New returns a Kit.
func New(o Options) *Kit {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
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

// skills lists where each agent looks for the user's Skills.
func (k *Kit) skills() []Skill {
	claude := cmp.Or(k.o.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(k.o.Home, ".claude"))
	codex := cmp.Or(k.o.Getenv("CODEX_HOME"), filepath.Join(k.o.Home, ".codex"))
	list := []Skill{
		{Agent: model.AgentClaudeCode, Path: filepath.Join(claude, "skills", "tokendot", "SKILL.md"), Found: isDir(claude)},
		{Agent: model.AgentCodex, Path: filepath.Join(k.o.Home, ".agents", "skills", "tokendot", "SKILL.md"), Found: isDir(codex)},
	}
	for i := range list {
		list[i].Installed = ours(list[i].Path)
	}
	return list
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// ours reports whether path holds a Skill this package wrote.
func ours(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && bytes.Contains(b, []byte(mark))
}

// Status reports what is installed.
func (k *Kit) Status(ctx context.Context) (Status, error) {
	mode, _, err := k.o.Setting(ctx, settingInstalled)
	if err != nil {
		return Status{}, err
	}
	st := Status{Command: Command{Path: k.command()}, Skills: k.skills()}
	_, err = os.Stat(st.Command.Path)
	st.Command.Installed = mode != "" && err == nil
	st.Command.OnPath = slices.ContainsFunc(filepath.SplitList(k.o.SearchPath()), func(d string) bool {
		return filepath.Clean(d) == filepath.Clean(k.binDir())
	})
	if !st.Command.OnPath && !k.o.windows {
		st.Hint = `export PATH="$HOME/.local/bin:$PATH"`
	}
	st.Installed = st.Command.Installed && !slices.ContainsFunc(st.Skills, func(s Skill) bool { return s.Found && !s.Installed })
	return st, nil
}

// temporary reports whether this program is in a place that is gone after it
// quits, so that a link to it would break: a mounted AppImage, or a macOS app
// that was opened without being moved to the Applications folder.
func (k *Kit) temporary() bool {
	return k.o.Getenv("APPIMAGE") != "" || strings.Contains(k.o.Executable, "/AppTranslocation/")
}

// Install puts the command and the Skill in place.
func (k *Kit) Install(ctx context.Context) (Status, error) {
	was, _, err := k.o.Setting(ctx, settingInstalled)
	if err != nil {
		return Status{}, err
	}
	list := k.skills()
	// Look at everything before changing anything.
	for _, s := range list {
		if _, err := os.Lstat(s.Path); err == nil && s.Found && !s.Installed {
			return Status{}, fmt.Errorf("%w: %s", ErrForeign, s.Path)
		}
	}
	if was == "" {
		for _, p := range k.commandFiles() {
			if foreignCommand(p) {
				return Status{}, fmt.Errorf("%w: %s", ErrForeign, p)
			}
		}
	}
	mode, err := k.writeCommand()
	if err != nil {
		return Status{}, err
	}
	for _, s := range list {
		if s.Found {
			if err := writeSkill(s.Path); err != nil {
				return Status{}, err
			}
		}
	}
	if err := k.o.SetSetting(ctx, settingInstalled, mode); err != nil {
		return Status{}, err
	}
	return k.Status(ctx)
}

// foreignCommand reports whether p holds something that is not a link to a
// tokendot program.
func foreignCommand(p string) bool {
	info, err := os.Lstat(p)
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return true
	}
	to, err := os.Readlink(p)
	return err != nil || !strings.HasPrefix(filepath.Base(to), "tokendot")
}

func (k *Kit) writeCommand() (mode string, err error) {
	if err := os.MkdirAll(k.binDir(), 0o755); err != nil {
		return "", err
	}
	files := k.commandFiles()
	p := files[0]
	switch {
	case k.o.windows:
		// Links need a privilege on Windows.
		if err := replaceFile(p, strings.NewReader("@\""+k.o.Executable+"\" %*\r\n"), 0o755); err != nil {
			return "", err
		}
		return modeLink, replaceFile(files[1],
			strings.NewReader("#!/bin/sh\nexec \""+filepath.ToSlash(k.o.Executable)+"\" \"$@\"\n"), 0o755)
	case k.temporary():
		f, err := os.Open(k.o.Executable)
		if err != nil {
			return "", err
		}
		defer f.Close()
		return modeCopy, replaceFile(p, f, 0o755)
	}
	tmp := p + ".new"
	_ = os.Remove(tmp)
	if err := os.Symlink(k.o.Executable, tmp); err != nil {
		return "", err
	}
	return modeLink, os.Rename(tmp, p)
}

func writeSkill(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return replaceFile(path, strings.NewReader(skill), 0o644)
}

// replaceFile writes a file next to path and moves it there, so that nothing
// ever sees half of it.
func replaceFile(path string, r io.Reader, perm os.FileMode) error {
	tmp := path + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	_, err = io.Copy(f, r)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Uninstall removes what Install made.
func (k *Kit) Uninstall(ctx context.Context) (Status, error) {
	was, _, err := k.o.Setting(ctx, settingInstalled)
	if err != nil {
		return Status{}, err
	}
	if was != "" {
		for _, f := range k.commandFiles() {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return Status{}, err
			}
		}
	}
	for _, s := range k.skills() {
		if !s.Installed {
			continue
		}
		if err := os.Remove(s.Path); err != nil {
			return Status{}, err
		}
		_ = os.Remove(filepath.Dir(s.Path)) // only when nothing else is in it
	}
	if err := k.o.SetSetting(ctx, settingInstalled, ""); err != nil {
		return Status{}, err
	}
	return k.Status(ctx)
}

// Refresh brings an installation up to date after TokenDot was updated or
// moved. It installs nothing that was not there, and it leaves a command or a
// Skill alone that the user deleted.
func (k *Kit) Refresh(ctx context.Context) error {
	was, _, err := k.o.Setting(ctx, settingInstalled)
	if err != nil || was == "" {
		return err
	}
	if _, err := os.Lstat(k.command()); err == nil {
		mode, err := k.writeCommand()
		if err != nil {
			return err
		}
		if mode != was {
			if err := k.o.SetSetting(ctx, settingInstalled, mode); err != nil {
				return err
			}
		}
	}
	for _, s := range k.skills() {
		if !s.Installed {
			continue
		}
		if b, err := os.ReadFile(s.Path); err == nil && string(b) != skill {
			if err := writeSkill(s.Path); err != nil {
				return err
			}
		}
	}
	return nil
}
