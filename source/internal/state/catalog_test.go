package state

import (
	"example.edu/6cc545/cw1/internal/model"
	"path/filepath"
	"strings"
	"testing"
)

func TestWeek03_Catalog(t *testing.T) {
	c := NewCatalog()
	a := []model.FileMetadata{{Name: "b.txt", Size: 0, SHA256: strings.Repeat("a", 64)}, {Name: "a.txt", Size: 1, SHA256: strings.Repeat("b", 64)}}
	if e := c.Replace(a); e != nil {
		t.Fatal(e)
	}
	a[0].Name = "mutated"
	got := c.Snapshot()
	if len(got) != 2 || got[0].Name != "a.txt" || got[1].Name != "b.txt" {
		t.Fatal("catalogue must copy and order input")
	}
	got[0].Name = "mutated"
	if c.Snapshot()[0].Name != "a.txt" {
		t.Fatal("snapshot aliases state")
	}
	bad := []model.FileMetadata{{Name: "../private", Size: 1, SHA256: "x"}}
	if c.Replace(bad) == nil {
		t.Fatal("invalid metadata accepted")
	}
	if c.Snapshot()[0].Name != "a.txt" {
		t.Fatal("rejected replacement changed state")
	}
}

func TestCatalogPersistsVersionMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	catalog, err := OpenCatalog(path)
	if err != nil {
		t.Fatal(err)
	}

	record := model.FileMetadata{
		Name:         "report.txt",
		Size:         4,
		SHA256:       strings.Repeat("a", 64),
		ModifiedUnix: 123,
		Version:      9,
		WriterID:     "node-b",
	}
	if err := catalog.Upsert(record); err != nil {
		t.Fatal(err)
	}

	restarted, err := OpenCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	got := restarted.Snapshot()
	if len(got) != 1 || got[0] != record {
		t.Fatalf("reopened catalogue = %#v, want %#v", got, record)
	}
}
