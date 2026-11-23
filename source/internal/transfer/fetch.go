package transfer

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"example.edu/6cc545/cw1/internal/storage"
)

const fetchTimeout = 30 * time.Second

var ErrNotImplemented = errors.New("TODO W10: verified transfer not implemented")

type Request struct {
	URL, AllowedHost, Name string
	Size                   int64
	SHA256                 string
}

// Fetch receives a client whose Transport has verified mTLS configuration.
// AllowedHost is host:port resolved from an authenticated active membership entry.
func Fetch(ctx context.Context, client *http.Client, store *storage.Store, r Request) (storage.Metadata, error) {
	if ctx == nil || client == nil || store == nil {
		return storage.Metadata{}, errors.New("context, HTTP client and store are required")
	}
	if err := ctx.Err(); err != nil {
		return storage.Metadata{}, err
	}
	if r.AllowedHost == "" || r.Size < 0 {
		return storage.Metadata{}, errors.New("valid allowed host and non-negative size are required")
	}
	if len(r.SHA256) != 64 {
		return storage.Metadata{}, storage.ErrIntegrity
	}
	if _, err := hex.DecodeString(r.SHA256); err != nil {
		return storage.Metadata{}, storage.ErrIntegrity
	}

	u, err := url.Parse(r.URL)
	if err != nil {
		return storage.Metadata{}, fmt.Errorf("invalid transfer URL: %w", err)
	}

	if u.Scheme != "https" ||
		u.Opaque != "" ||
		u.Host == "" ||
		u.User != nil ||
		u.Fragment != "" {
		return storage.Metadata{}, errors.New("transfer URL must be a valid HTTPS URL without userinfo or fragment")
	}

	if !strings.EqualFold(u.Host, r.AllowedHost) {
		return storage.Metadata{}, errors.New("transfer destination does not match the authenticated membership host")
	}

	// Bound the complete operation, even when the caller's context has no deadline.
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return storage.Metadata{}, fmt.Errorf("create transfer request: %w", err)
	}
	req.Header.Set("Accept-Encoding", "identity")

	// Clone the client so redirect policy cannot mutate a shared client.
	safeClient := *client
	safeClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := safeClient.Do(req)
	if err != nil {
		return storage.Metadata{}, fmt.Errorf("fetch transfer content: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return storage.Metadata{}, fmt.Errorf("transfer returned HTTP status %d", resp.StatusCode)
	}

	if resp.ContentLength >= 0 && resp.ContentLength != r.Size {
		return storage.Metadata{}, fmt.Errorf(
			"transfer content length mismatch: expected %d, received %d",
			r.Size,
			resp.ContentLength,
		)
	}

	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" &&
		!strings.EqualFold(encoding, "identity") {
		return storage.Metadata{}, errors.New("encoded transfer responses are not supported")
	}

	metadata, err := store.Put(fetchCtx, r.Name, resp.Body, r.Size, r.SHA256)
	if err != nil {
		return storage.Metadata{}, fmt.Errorf("verify and commit transferred content: %w", err)
	}

	return metadata, nil
}
