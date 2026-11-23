package syncstate

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"example.edu/6cc545/cw1/internal/config"
	"example.edu/6cc545/cw1/internal/storage"
)

const maxConflictFileSize int64 = 10 << 20

var ErrEquivocation = errors.New("same writer and version disagree")

type Versioned struct {
	storage.Metadata
	Version  uint64 `json:"version"`
	WriterID string `json:"writer_id"`
}

func validateVersioned(v Versioned) error {
	if err := storage.ValidateName(v.Name); err != nil {
		return fmt.Errorf("invalid filename: %w", err)
	}
	if v.Size < 0 || v.Size > maxConflictFileSize {
		return errors.New("file size is outside the supported bounds")
	}
	if len(v.SHA256) != 64 {
		return errors.New("SHA-256 must contain 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(v.SHA256); err != nil {
		return errors.New("SHA-256 must contain 64 hexadecimal characters")
	}
	if v.Version == 0 {
		return errors.New("logical version must be positive")
	}
	if !config.ValidID(v.WriterID) {
		return errors.New("invalid writer ID")
	}
	return nil
}

// Compare returns -1 if a loses, +1 if a wins, and 0 for identical content
// from the same writer and logical version.
func Compare(a, b Versioned) (int, error) {
	if err := validateVersioned(a); err != nil {
		return 0, fmt.Errorf("invalid first record: %w", err)
	}
	if err := validateVersioned(b); err != nil {
		return 0, fmt.Errorf("invalid second record: %w", err)
	}
	if a.Name != b.Name {
		return 0, errors.New("cannot compare different logical filenames")
	}

	if a.Version > b.Version {
		return 1, nil
	}
	if a.Version < b.Version {
		return -1, nil
	}

	if a.WriterID > b.WriterID {
		return 1, nil
	}
	if a.WriterID < b.WriterID {
		return -1, nil
	}

	if a.Size != b.Size || !strings.EqualFold(a.SHA256, b.SHA256) {
		return 0, ErrEquivocation
	}

	return 0, nil
}
