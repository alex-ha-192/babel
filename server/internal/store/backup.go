package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// backupsKept is how many nightly copies stay (S-24).
const backupsKept = 7

// Backup makes today's copy of the database in dir, unless there is one, and
// deletes all but the newest copies. The copy holds password hashes and
// highlights, so only the server's user can read it.
func (d *DB) Backup(ctx context.Context, dir string, now time.Time) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name := filepath.Join(dir, "babel-"+now.UTC().Format("2006-01-02")+".db")
	if _, err := os.Stat(name); err == nil {
		return nil
	}
	// Written under another name, so a half-made copy never looks finished.
	tmp := name + ".tmp"
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		return err
	}
	defer os.Remove(tmp)
	if _, err := d.W.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, name); err != nil {
		return err
	}
	all, err := filepath.Glob(filepath.Join(dir, "babel-????-??-??.db"))
	if err != nil {
		return err
	}
	slices.Sort(all)
	for _, old := range all[:max(len(all)-backupsKept, 0)] {
		if err := os.Remove(old); err != nil {
			return err
		}
	}
	return nil
}
