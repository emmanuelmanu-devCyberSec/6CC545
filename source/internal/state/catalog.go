package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"example.edu/6cc545/cw1/internal/model"
)

// Catalog stores file metadata; file contents remain in storage.Store.
type Catalog struct {
	mu          sync.RWMutex
	files       []model.FileMetadata
	persistPath string
}

func NewCatalog() *Catalog { return &Catalog{files: []model.FileMetadata{}} }

// OpenCatalog loads file metadata from a durable JSON manifest.
func OpenCatalog(path string) (*Catalog, error) {
	if path == "" {
		return nil, errors.New("catalogue path is required")
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("create catalogue directory: %w", err)
	}

	catalog := &Catalog{
		files:       []model.FileMetadata{},
		persistPath: path,
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return catalog, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read catalogue manifest: %w", err)
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var files []model.FileMetadata
	if err := decoder.Decode(&files); err != nil {
		return nil, fmt.Errorf("decode catalogue manifest: %w", err)
	}

	var extra any
	if err := decoder.Decode(&extra); err == nil {
		return nil, errors.New("catalogue manifest contains trailing data")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("decode catalogue manifest trailer: %w", err)
	}

	if err := validateCatalogFiles(files); err != nil {
		return nil, fmt.Errorf("validate catalogue manifest: %w", err)
	}

	catalog.files = append([]model.FileMetadata{}, files...)
	sort.Slice(catalog.files, func(i, j int) bool {
		return catalog.files[i].Name < catalog.files[j].Name
	})
	return catalog, nil
}

// ErrDuplicateFile is returned when a filename already exists in the catalogue.
var ErrDuplicateFile = errors.New("duplicate filename")

// Add validates and inserts one file metadata record into the catalogue.
func (c *Catalog) Add(f model.FileMetadata) error {
	// Validate the metadata before modifying the catalogue.
	if err := f.Validate(); err != nil {
		return err
	}

	// Lock the catalogue to prevent concurrent updates.
	c.mu.Lock()
	defer c.mu.Unlock()

	// Reject duplicate filenames without replacing existing records.
	for _, existing := range c.files {
		if existing.Name == f.Name {
			return ErrDuplicateFile
		}
	}

	// Add the validated metadata record.
	c.files = append(c.files, f)

	// Keep the catalogue sorted by filename.
	sort.Slice(c.files, func(i, j int) bool {
		return c.files[i].Name < c.files[j].Name
	})

	return c.persistLocked()
}

// Upsert atomically inserts or replaces metadata for one filename.
// It validates the incoming record before modifying the catalogue.
func (c *Catalog) Upsert(f model.FileMetadata) error {
	// Reject invalid metadata before acquiring the catalogue lock.
	if err := f.Validate(); err != nil {
		return err
	}

	// Lock the catalogue to prevent concurrent modifications
	// while searching, inserting, or replacing a record.
	c.mu.Lock()
	defer c.mu.Unlock()

	// Check whether the filename already exists in the catalogue.
	for i, existing := range c.files {
		if existing.Name == f.Name {
			// Replace the existing metadata with the newer record.
			c.files[i] = f

			// Keep the catalogue sorted by filename.
			sort.Slice(c.files, func(i, j int) bool {
				return c.files[i].Name < c.files[j].Name
			})
			return c.persistLocked()
		}
	}

	// The filename does not exist, so insert it as a new record.
	c.files = append(c.files, f)

	// Maintain the catalogue's filename ordering after insertion.
	sort.Slice(c.files, func(i, j int) bool {
		return c.files[i].Name < c.files[j].Name
	})

	return c.persistLocked()
}

func (c *Catalog) Replace(input []model.FileMetadata) error {
	// Copy the input so changes to the caller's slice cannot affect
	// the catalogue while validation is in progress.
	candidate := append([]model.FileMetadata{}, input...)

	// Validate every record and reject duplicate filenames before
	// modifying the existing catalogue.
	if err := validateCatalogFiles(candidate); err != nil {
		return err
	}

	// Sort the validated candidate by filename for deterministic output.
	sort.Slice(candidate, func(i, j int) bool {
		return candidate[i].Name < candidate[j].Name
	})

	// Replace the current catalogue atomically under the write lock.
	c.mu.Lock()
	defer c.mu.Unlock()
	c.files = candidate

	return c.persistLocked()
}

func validateCatalogFiles(files []model.FileMetadata) error {
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		if err := file.Validate(); err != nil {
			return err
		}

		if seen[file.Name] {
			return ErrDuplicateFile
		}
		seen[file.Name] = true
	}
	return nil
}

// persistLocked writes a complete temporary document before replacing the manifest.
func (c *Catalog) persistLocked() error {
	if c.persistPath == "" {
		return nil
	}

	data, err := json.Marshal(c.files)
	if err != nil {
		return fmt.Errorf("encode catalogue manifest: %w", err)
	}

	temp, err := os.CreateTemp(filepath.Dir(c.persistPath), ".catalog-*.tmp")
	if err != nil {
		return fmt.Errorf("create catalogue manifest temporary file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)

	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write catalogue manifest: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync catalogue manifest: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close catalogue manifest: %w", err)
	}
	if err := os.Rename(tempPath, c.persistPath); err != nil {
		return fmt.Errorf("replace catalogue manifest: %w", err)
	}
	return nil
}

func (c *Catalog) Snapshot() []model.FileMetadata {
	// Acquire a read lock while copying the current metadata.
	c.mu.RLock()
	defer c.mu.RUnlock()

	// Return an independent slice so callers cannot modify the
	// catalogue by changing the returned snapshot.
	files := make([]model.FileMetadata, len(c.files))
	copy(files, c.files)

	// Keep the snapshot ordered by filename.
	sort.Slice(files, func(i, j int) bool {
		return files[i].Name < files[j].Name
	})

	return files
}

var _ = errors.New
var _ = sort.Slice
