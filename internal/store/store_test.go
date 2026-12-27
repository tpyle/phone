package store_test

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tpyle/phone/internal/store"
)

func open(tb testing.TB, path string) *store.Store {
	tb.Helper()
	s, err := store.Open(path, 0)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = s.Close() })
	return s
}

func must(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func TestRoomsSurviveReopening(t *testing.T) {
	// The name has characters with a meaning in URLs.
	name := "a b?c#d%20.db"
	if runtime.GOOS == "windows" {
		name = "a b#d%20.db" // question marks are not allowed there
	}
	path := filepath.Join(t.TempDir(), name)
	s := open(t, path)
	if rooms, err := s.Load(); err != nil || len(rooms) != 0 {
		t.Fatalf("new database: %v, %v", rooms, err)
	}
	must(t, s.Save("AAAAA", []byte("old")))
	must(t, s.Save("AAAAA", []byte("new\x00\xff")))
	must(t, s.Save("BBBBB", []byte("b")))
	must(t, s.Save("CCCCC", []byte("c")))
	must(t, s.Delete("BBBBB"))
	must(t, s.Delete("ZZZZZ"))
	must(t, s.Close())
	if _, err := os.Stat(path); err != nil {
		t.Errorf("database is not where it should be: %v", err)
	}

	rooms, err := open(t, path).Load()
	must(t, err)
	if len(rooms) != 2 || !bytes.Equal(rooms["AAAAA"], []byte("new\x00\xff")) || string(rooms["CCCCC"]) != "c" {
		t.Errorf("rooms = %q", rooms)
	}
}

func TestOnlyOneServerAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phone.db")
	first := open(t, path)
	if s, err := store.Open(path, 50*time.Millisecond); err == nil {
		_ = s.Close()
		t.Fatal("opened a database that is in use")
	}
	// A server that starts while the other shuts down sees its last changes.
	time.AfterFunc(100*time.Millisecond, func() {
		_ = first.Save("AAAAA", []byte("last"))
		_ = first.Close()
	})
	second, err := store.Open(path, 10*time.Second)
	must(t, err)
	defer func() { _ = second.Close() }()
	rooms, err := second.Load()
	must(t, err)
	if string(rooms["AAAAA"]) != "last" {
		t.Errorf("rooms = %q", rooms)
	}
}

func TestOpenErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := store.Open(filepath.Join(dir, "missing", "phone.db"), 0); err == nil {
		t.Error("no error for a missing directory")
	}

	garbage := filepath.Join(dir, "garbage.db")
	must(t, os.WriteFile(garbage, bytes.Repeat([]byte("not a database "), 100), 0o600))
	if _, err := store.Open(garbage, 0); err == nil {
		t.Error("no error for a file that is not a database")
	}

	future := filepath.Join(dir, "future.db")
	must(t, open(t, future).Close())
	db, err := sql.Open("sqlite", future)
	must(t, err)
	_, err = db.Exec("PRAGMA user_version = 99")
	must(t, err)
	must(t, db.Close())
	if _, err := store.Open(future, 0); err == nil {
		t.Error("no error for a database from a newer version")
	}
}

func TestClosedStore(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "phone.db"))
	must(t, s.Close())
	if _, err := s.Load(); err == nil {
		t.Error("load succeeded")
	}
	if err := s.Save("AAAAA", nil); err == nil {
		t.Error("save succeeded")
	}
}

// BenchmarkSave replaces a room of the size that a large game reaches.
func BenchmarkSave(b *testing.B) {
	s := open(b, filepath.Join(b.TempDir(), "phone.db"))
	data := bytes.Repeat([]byte("x"), 1_600_000)
	for i := 0; b.Loop(); i++ {
		must(b, s.Save(fmt.Sprint(i%10), data))
	}
}
