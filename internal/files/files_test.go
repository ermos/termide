package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// An agent editing the file behind the editor's back must never be overwritten.
func TestWriteDetectsConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Write(path, "two", f.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("agent"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(path, "three", v); !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v, want a conflict", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "agent" {
		t.Fatalf("file was overwritten with %q", data)
	}
}

func TestSearchOutsideRepository(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("x\nHello: World\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Search(dir, "hello:")
	if err != nil || len(got) != 1 || got[0].Path != "a.go" || got[0].Line != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := Search(dir, "absent"); err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}
