package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRecoverRemovesAbandonedTemporaryFiles(t *testing.T) {
	root := t.TempDir()
	store, err := New(root, 1024)
	if err != nil {
		t.Fatal(err)
	}

	committed := []byte("committed")
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), committed, 0600); err != nil {
		t.Fatal(err)
	}
	tempPath := filepath.Join(root, ".w07-tmp-abandoned")
	if err := os.WriteFile(tempPath, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := store.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(tempPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned temporary file was not removed: %v", err)
	}

	reader, _, err := store.Open("keep.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(committed) {
		t.Fatalf("recovered content = %q, want %q", got, committed)
	}
}

func TestRecoverRejectsSymbolicLinks(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "store")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked.txt")
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic-link creation is unavailable: %v", err)
		}
		t.Fatal(err)
	}

	store, err := New(root, 1024)
	if err != nil {
		t.Fatal(err)
	}
	err = store.Recover(context.Background())
	if err == nil || !strings.Contains(err.Error(), "symlink not permitted") {
		t.Fatalf("Recover error = %v, want symlink rejection", err)
	}
}
