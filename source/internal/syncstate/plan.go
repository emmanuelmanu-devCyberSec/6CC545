package syncstate

import (
	"context"
	"errors"
	"sort"
	"sync"

	"example.edu/6cc545/cw1/internal/storage"
)

// NameLocks coordinates writes to individual filenames.
// Different filenames can be processed concurrently.
type NameLocks struct {
	mu    sync.Mutex
	locks map[string]*nameLock
}

type nameLock struct {
	token chan struct{}
	refs  int
}

func NewNameLocks() *NameLocks {
	return &NameLocks{
		locks: make(map[string]*nameLock),
	}
}

// Acquire obtains exclusive ownership of one filename.
// The returned release function must be called exactly once.
func (n *NameLocks) Acquire(
	ctx context.Context,
	name string,
) (func(), error) {
	if n == nil || ctx == nil {
		return nil, errors.New("lock manager and context are required")
	}

	if err := storage.ValidateName(name); err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	n.mu.Lock()

	lock, exists := n.locks[name]
	if !exists {
		lock = &nameLock{
			token: make(chan struct{}, 1),
		}
		n.locks[name] = lock
	}

	lock.refs++
	n.mu.Unlock()

	select {
	case lock.token <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-lock.token
			n.removeReference(name, lock)
			return nil, err
		}

		var once sync.Once
		release := func() {
			once.Do(func() {
				<-lock.token
				n.removeReference(name, lock)
			})
		}

		return release, nil

	case <-ctx.Done():
		n.removeReference(name, lock)
		return nil, ctx.Err()
	}
}

func (n *NameLocks) removeReference(name string, lock *nameLock) {
	n.mu.Lock()
	defer n.mu.Unlock()

	lock.refs--
	if lock.refs == 0 {
		delete(n.locks, name)
	}
}

// Plan returns remote winners sorted by name without mutating either input.
// An identical remote version is omitted. Duplicate logical names are invalid.
func Plan(local, remote []Versioned) ([]Versioned, error) {
	localByName := make(map[string]Versioned, len(local))
	remoteByName := make(map[string]Versioned, len(remote))

	for _, record := range local {
		if err := validateVersioned(record); err != nil {
			return nil, err
		}
		if _, exists := localByName[record.Name]; exists {
			return nil, errors.New("duplicate local filename")
		}
		localByName[record.Name] = record
	}

	for _, record := range remote {
		if err := validateVersioned(record); err != nil {
			return nil, err
		}
		if _, exists := remoteByName[record.Name]; exists {
			return nil, errors.New("duplicate remote filename")
		}
		remoteByName[record.Name] = record
	}

	plan := make([]Versioned, 0)

	for name, remoteRecord := range remoteByName {
		localRecord, exists := localByName[name]

		if !exists {
			plan = append(plan, remoteRecord)
			continue
		}

		result, err := Compare(remoteRecord, localRecord)
		if err != nil {
			return nil, err
		}

		if result > 0 {
			plan = append(plan, remoteRecord)
		}
	}

	sort.Slice(plan, func(i, j int) bool {
		return plan[i].Name < plan[j].Name
	})

	return plan, nil
}
