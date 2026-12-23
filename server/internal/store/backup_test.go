package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A backup put in place of the database holds what was there (S-24).
func TestBackupAndRestore(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	db, err := Open(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec("INSERT INTO settings (key, value) VALUES ('mark', 'kept')"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(data, "backups")
	day := time.Date(2027, 1, 5, 3, 0, 0, 0, time.UTC)
	for i := range 10 {
		for range 2 { // a second call on the same day does nothing
			if err := db.Backup(ctx, dir, day.AddDate(0, 0, i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	db.Close()
	files, _ := os.ReadDir(dir)
	if len(files) != backupsKept || files[0].Name() != "babel-2027-01-08.db" {
		t.Fatal(files)
	}
	newest := filepath.Join(dir, files[len(files)-1].Name())
	if info, err := os.Stat(newest); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode(), err)
	}
	restored := t.TempDir()
	copied, err := os.ReadFile(newest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restored, "babel.db"), copied, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, restored)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	if err := db.R.QueryRow("SELECT value FROM settings WHERE key = 'mark'").Scan(&v); err != nil || v != "kept" {
		t.Fatal(v, err)
	}
}
