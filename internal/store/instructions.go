package store

import (
	"context"
	"database/sql"
)

// InstructionVersion is one state of an instruction file: what TokenDot knows
// of a CLAUDE.md or AGENTS.md without keeping a word of it.
type InstructionVersion struct {
	Path   string // with symbolic links resolved
	SeenAt int64  // when this content was noticed
	At     int64  // when the file was written
	Hash   string // "" when the file was gone
	Size   int64
	Mtime  int64 // unix ns, as last seen with this content
}

// Instructions returns the recorded states of every instruction file, by path
// and in order of time.
func (s *Store) Instructions(ctx context.Context) ([]InstructionVersion, error) {
	var out []InstructionVersion
	err := s.each(ctx, "SELECT path, seen_at, at, hash, size, mtime FROM instruction_versions ORDER BY path, seen_at", nil,
		func(scan func(...any) error) error {
			var v InstructionVersion
			if err := scan(&v.Path, &v.SeenAt, &v.At, &v.Hash, &v.Size, &v.Mtime); err != nil {
				return err
			}
			out = append(out, v)
			return nil
		})
	return out, err
}

// SaveInstruction adds a state, or replaces the one of the same path and time.
func (s *Store) SaveInstruction(ctx context.Context, v InstructionVersion) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO instruction_versions (path, seen_at, at, hash, size, mtime) VALUES (?, ?, ?, ?, ?, ?)",
			v.Path, v.SeenAt, v.At, v.Hash, v.Size, v.Mtime)
		return err
	})
}
