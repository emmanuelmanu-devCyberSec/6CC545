package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	pb "example.edu/6cc545/cw1/api/files/v1"
	"example.edu/6cc545/cw1/internal/config"
	"example.edu/6cc545/cw1/internal/events"
	"example.edu/6cc545/cw1/internal/httpapi"
	"example.edu/6cc545/cw1/internal/ipc"
	"example.edu/6cc545/cw1/internal/membership"
	"example.edu/6cc545/cw1/internal/model"
	"example.edu/6cc545/cw1/internal/rpcfiles"
	"example.edu/6cc545/cw1/internal/security"
	"example.edu/6cc545/cw1/internal/state"
	"example.edu/6cc545/cw1/internal/storage"
	"example.edu/6cc545/cw1/internal/syncstate"
	"example.edu/6cc545/cw1/internal/transfer"
	jwt "github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const (
	maxGossipRequestBytes  = 64 << 10
	maxGossipResponseBytes = 64 << 10
	maxGossipCandidates    = 32
	maxGossipQueue         = 32
	maxGossipCallsPerRound = 4
	gossipInterval         = time.Second
	syncWorkerCount        = 2
	syncQueueSize          = 32
	syncInterval           = 30 * time.Second
)

type gossipTarget struct {
	id      string
	address string
}

type gossipResponse struct {
	Announcement membership.Announcement   `json:"announcement"`
	Candidates   []membership.Announcement `json:"candidates"`
}

// startFileAddedConsumers attaches two independent consumers to file.added events.
// The counter tracks received metadata events, while the logger records
// structured diagnostic information without accessing file contents.
func startFileAddedConsumers(
	ctx context.Context,
	bus *events.Bus,
) (func(context.Context) error, error) {
	counterSub, err := bus.Subscribe("file.added")
	if err != nil {
		return nil, err
	}

	loggerSub, err := bus.Subscribe("file.added")
	if err != nil {
		counterSub.Cancel()
		return nil, err
	}

	var count atomic.Uint64
	var wg sync.WaitGroup
	var stopOnce sync.Once

	consumerCtx, cancel := context.WithCancel(ctx)

	// Consumer 1: count each received file metadata event.
	wg.Add(1)
	go func() {
		defer wg.Done()

		for {
			select {
			case <-consumerCtx.Done():
				return
			case event, ok := <-counterSub.C:
				if !ok {
					return
				}

				total := count.Add(1)
				log.Printf(
					"event_counter count=%d event_id=%q name=%q",
					total, event.ID, event.Name,
				)
			}
		}
	}()

	// Consumer 2: log structured event metadata for diagnostics.
	wg.Add(1)
	go func() {
		defer wg.Done()

		for {
			select {
			case <-consumerCtx.Done():
				return
			case event, ok := <-loggerSub.C:
				if !ok {
					return
				}

				log.Printf(
					"event_received id=%q kind=%q origin=%q name=%q",
					event.ID, event.Kind, event.Origin, event.Name,
				)
			}
		}
	}()

	// Cancel both consumers and release their subscriptions safely.
	stop := func(shutdownCtx context.Context) error {
		stopOnce.Do(func() {
			cancel()
			counterSub.Cancel()
			loggerSub.Cancel()
		})

		return waitForWorkers(shutdownCtx, &wg)
	}

	return stop, nil
}

// waitForWorkers waits for application-owned goroutines until the
// supplied shutdown context expires.
func waitForWorkers(ctx context.Context, wg *sync.WaitGroup) error {
	done := make(chan struct{})

	go func() {
		defer close(done)
		wg.Wait()
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// startFileReconciliation starts a bounded pool of workers that synchronise
// files when events arrive and periodically reconcile peers to recover
// updates missed because of dropped event notifications.
func startFileReconciliation(
	ctx context.Context,
	c config.Config,
	reg *state.Registry,
	cat *state.Catalog,
	store *storage.Store,
	bus *events.Bus,
	nameLocks *syncstate.NameLocks,
	jwtKey []byte,
) (func(context.Context) error, error) {
	// Subscribe to file-added events to trigger reconciliation.
	sub, err := bus.Subscribe("file.added")
	if err != nil {
		return nil, fmt.Errorf("subscribe to file events: %w", err)
	}

	workerCtx, cancel := context.WithCancel(ctx)

	// The fixed-size queue and worker pool bound concurrent synchronisation.
	queue := make(chan string, syncQueueSize)

	var mu sync.Mutex
	pending := make(map[string]bool)
	var wg sync.WaitGroup
	var stopOnce sync.Once

	// enqueue prevents duplicate jobs for the same peer.
	// If the queue is full, periodic reconciliation will retry later.
	enqueue := func(peerID string) {
		if peerID == "" || peerID == c.ID {
			return
		}

		mu.Lock()
		defer mu.Unlock()

		if pending[peerID] {
			return
		}

		pending[peerID] = true

		select {
		case queue <- peerID:
		default:
			delete(pending, peerID)
		}
	}

	// Schedule reconciliation for every registered online peer.
	enqueueAll := func() {
		for _, peer := range reg.Snapshot() {
			if peer.Status != "offline" {
				enqueue(peer.ID)
			}
		}
	}

	// Start a fixed number of workers.
	for i := 0; i < syncWorkerCount; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for {
				select {
				case <-workerCtx.Done():
					return

				case peerID := <-queue:
					var syncErr error

					// Allow one initial attempt and two retries.
					for attempt := 0; attempt < 3; attempt++ {
						syncErr = reconcilePeer(
							workerCtx,
							c,
							peerID,
							reg,
							cat,
							store,
							bus,
							nameLocks,
							jwtKey,
						)

						if syncErr == nil || workerCtx.Err() != nil {
							break
						}

						// Apply increasing retry delays without blocking shutdown.
						delay := time.Duration(200*(1<<attempt)) * time.Millisecond
						timer := time.NewTimer(delay)

						select {
						case <-workerCtx.Done():
							timer.Stop()
						case <-timer.C:
						}

						if workerCtx.Err() != nil {
							break
						}
					}

					if syncErr != nil && workerCtx.Err() == nil {
						log.Printf(
							"file_reconciliation peer=%s error=%v",
							peerID,
							syncErr,
						)
					}

					// Allow the peer to be scheduled again after this job finishes.
					mu.Lock()
					delete(pending, peerID)
					mu.Unlock()
				}
			}
		}()
	}

	// Perform an initial reconciliation when the workers start.
	enqueueAll()

	// The dispatcher handles event-triggered and periodic reconciliation.
	wg.Add(1)
	go func() {
		defer wg.Done()

		ticker := time.NewTicker(syncInterval)
		defer ticker.Stop()

		for {
			select {
			case <-workerCtx.Done():
				return

			case _, ok := <-sub.C:
				if !ok {
					return
				}
				enqueueAll()

			case <-ticker.C:
				enqueueAll()
			}
		}
	}()

	// Stop cancels the workers and dispatcher, closes the subscription,
	// and waits for them to exit within the supplied shutdown deadline.
	stop := func(shutdownCtx context.Context) error {
		stopOnce.Do(func() {
			cancel()
			sub.Cancel()
		})

		return waitForWorkers(shutdownCtx, &wg)
	}

	return stop, nil
}

// reconcilePeer retrieves a peer's metadata, compares logical versions,
// and transfers files for which the remote peer has a winning version.
func reconcilePeer(
	ctx context.Context,
	c config.Config,
	peerID string,
	reg *state.Registry,
	cat *state.Catalog,
	store *storage.Store,
	bus *events.Bus,
	nameLocks *syncstate.NameLocks,
	jwtKey []byte,
) error {
	// Resolve the peer from the current membership registry.
	peer, err := reg.Get(peerID)
	if err != nil {
		return err
	}

	if peer.Status == "offline" {
		return nil
	}

	// Create a short-lived writer token for the authenticated gRPC request.
	token, err := makeWriterToken(
		c.ID,
		jwtKey,
		c.JWTIssuer,
		c.JWTAudience,
	)
	if err != nil {
		return fmt.Errorf("create reconciliation token: %w", err)
	}

	// Fetch remote metadata over the authenticated gRPC connection.
	response, err := rpcfiles.FetchSecure(
		ctx,
		peer.GRPCAddress,
		c.ID,
		c.Timeout,
		c.TLSCertFile,
		c.TLSKeyFile,
		c.CAFile,
		peer.ID,
		"Bearer "+token,
	)
	if err != nil {
		return fmt.Errorf("fetch peer metadata: %w", err)
	}

	// Verify that the metadata response identifies the expected peer.
	if response.GetNodeId() != peer.ID {
		return errors.New("peer metadata identity mismatch")
	}

	// Convert remote metadata into versioned records for conflict resolution.
	remote := make([]syncstate.Versioned, 0, len(response.GetFiles()))
	remoteByName := make(map[string]model.FileMetadata, len(response.GetFiles()))

	for _, file := range response.GetFiles() {
		if file == nil {
			return errors.New("peer returned nil file metadata")
		}

		metadata := model.FileMetadata{
			Name:         file.GetName(),
			Size:         file.GetSize(),
			SHA256:       file.GetSha256(),
			ModifiedUnix: file.GetModifiedUnix(),
			Version:      file.GetVersion(),
			WriterID:     file.GetWriterId(),
		}

		// Ignore metadata without a logical version. Do not invent versions
		// for files recovered from storage without version information.
		if metadata.Version == 0 || metadata.WriterID == "" {
			continue
		}

		record := syncstate.Versioned{
			Metadata: storage.Metadata{
				Name:   metadata.Name,
				Size:   metadata.Size,
				SHA256: metadata.SHA256,
			},
			Version:  metadata.Version,
			WriterID: metadata.WriterID,
		}

		remote = append(remote, record)
		remoteByName[metadata.Name] = metadata
	}

	// Build the local versioned metadata snapshot.
	// Unversioned local files are excluded from conflict planning.
	local := make([]syncstate.Versioned, 0)

	for _, file := range cat.Snapshot() {
		if file.Version == 0 || file.WriterID == "" {
			continue
		}

		local = append(local, syncstate.Versioned{
			Metadata: storage.Metadata{
				Name:   file.Name,
				Size:   file.Size,
				SHA256: file.SHA256,
			},
			Version:  file.Version,
			WriterID: file.WriterID,
		})
	}

	// Plan returns only remote winners and performs no network or storage I/O.
	plan, err := syncstate.Plan(local, remote)
	if err != nil {
		return fmt.Errorf("plan peer reconciliation: %w", err)
	}

	for _, candidate := range plan {
		// Stop processing immediately when the node is shutting down.
		if err := ctx.Err(); err != nil {
			return err
		}

		// Acquire exclusive ownership of this filename so another local write
		// or reconciliation cannot replace it during the transfer.
		release, err := nameLocks.Acquire(ctx, candidate.Name)
		if err != nil {
			return err
		}

		// Keep the lock scoped to this candidate and guarantee its release
		// whether the operation succeeds, fails or is skipped.
		candidateErr := func() error {
			defer release()

			// Recheck the current catalogue version because the original
			// reconciliation plan may have become stale while waiting for the lock.
			var current *model.FileMetadata

			for _, file := range cat.Snapshot() {
				if file.Name == candidate.Name {
					copy := file
					current = &copy
					break
				}
			}

			if current != nil {
				// Do not overwrite files whose logical version is unknown.
				if current.Version == 0 || current.WriterID == "" {
					return nil
				}

				// Build the current local record for deterministic conflict comparison.
				localRecord := syncstate.Versioned{
					Metadata: storage.Metadata{
						Name:   current.Name,
						Size:   current.Size,
						SHA256: current.SHA256,
					},
					Version:  current.Version,
					WriterID: current.WriterID,
				}

				// Confirm that the remote candidate is still the winning version.
				result, compareErr := syncstate.Compare(candidate, localRecord)
				if compareErr != nil {
					// Identical writer/version metadata with different content
					// represents equivocation and must not be transferred.
					if errors.Is(compareErr, syncstate.ErrEquivocation) {
						log.Printf(
							"file_reconciliation equivocation name=%q peer=%s",
							candidate.Name,
							peer.ID,
						)
						return nil
					}

					return fmt.Errorf(
						"compare current version for %q: %w",
						candidate.Name,
						compareErr,
					)
				}

				// Skip the transfer if the local record is now equal or newer.
				if result <= 0 {
					return nil
				}
			}

			// Retrieve the remote metadata associated with this planned winner.
			metadata, exists := remoteByName[candidate.Name]
			if !exists {
				return nil
			}

			// Accept only a valid HTTPS peer address.
			peerURL, parseErr := url.Parse(peer.HTTPAddress)
			if parseErr != nil ||
				peerURL.Scheme != "https" ||
				peerURL.Host == "" ||
				peerURL.User != nil {
				return fmt.Errorf("invalid peer HTTPS address for %s", peer.ID)
			}

			// Configure mutual TLS authentication for the expected peer identity.
			tlsConfig, tlsErr := security.ClientTLS(
				c.TLSCertFile,
				c.TLSKeyFile,
				c.CAFile,
				peer.ID,
			)
			if tlsErr != nil {
				return fmt.Errorf(
					"create TLS client for peer %s: %w",
					peer.ID,
					tlsErr,
				)
			}

			// Create a dedicated transport and close its idle connections afterwards.
			transport := &http.Transport{
				TLSClientConfig: tlsConfig,
			}
			defer transport.CloseIdleConnections()

			// Enforce the configured timeout and reject HTTP redirects.
			client := &http.Client{
				Transport: transport,
				Timeout:   c.Timeout,
				CheckRedirect: func(
					req *http.Request,
					via []*http.Request,
				) error {
					return http.ErrUseLastResponse
				},
			}

			// Construct the authenticated peer file endpoint for this filename.
			fileURL := strings.TrimRight(peer.HTTPAddress, "/") +
				"/v1/peer/files/" + url.PathEscape(candidate.Name)

			// Fetch verifies the downloaded size and SHA-256 before Store.Put
			// commits the content. Keep the filename lock held throughout.
			if _, fetchErr := transfer.Fetch(
				ctx,
				client,
				store,
				transfer.Request{
					URL:         fileURL,
					AllowedHost: peerURL.Host,
					Name:        candidate.Name,
					Size:        candidate.Size,
					SHA256:      candidate.SHA256,
				},
			); fetchErr != nil {
				// Return the error so the reconciliation worker can retry the job.
				return fmt.Errorf(
					"transfer %q from peer %s: %w",
					candidate.Name,
					peer.ID,
					fetchErr,
				)
			}

			// Update winner metadata only after verified content has been stored.
			if err := cat.Upsert(metadata); err != nil {
				return fmt.Errorf(
					"update catalogue for %q: %w",
					candidate.Name,
					err,
				)
			}

			// Publish the file event only after both content and metadata commit.
			event := events.Event{
				ID: fmt.Sprintf(
					"sync-%s-%d",
					c.ID,
					time.Now().UnixNano(),
				),
				Kind:   "file.added",
				Origin: c.ID,
				Name:   candidate.Name,
			}

			if _, err := bus.Publish(event); err != nil {
				return fmt.Errorf(
					"publish event for %q: %w",
					candidate.Name,
					err,
				)
			}

			return nil
		}()

		// Propagate failures to the worker's retry and backoff mechanism.
		if candidateErr != nil {
			return candidateErr
		}
	}

	return nil

}

func expireRegisteredPeers(
	table *membership.Table,
	registry *state.Registry,
	now time.Time,
) error {
	var errs []error

	for _, peerID := range table.Expire(now) {
		if err := registry.SetStatus(peerID, "offline"); err != nil {
			errs = append(errs, fmt.Errorf("mark expired peer %s offline: %w", peerID, err))
		}
	}

	return errors.Join(errs...)
}

// loadSeed registers metadata only; it does not imply that file contents exist.
func loadSeed(c *state.Catalog, path string) error {
	if path == "" {
		return nil
	}

	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	b, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return err
	}
	if len(b) > 65536 {
		return errors.New("seed exceeds 64 KiB")
	}

	var data []model.FileMetadata
	if err = json.Unmarshal(b, &data); err != nil {
		return err
	}

	// Preserve metadata recovered from committed storage while adding seed-only
	// records. Replace validates the combined catalogue atomically.
	data = append(c.Snapshot(), data...)
	return c.Replace(data)
}

// forwardFileAdded converts a local file.added event into an IPC notification
// and sends it to registered peers through their private mTLS HTTPS endpoints.
// The event ID and original node ID are preserved in the IPC message.
func forwardFileAdded(
	ctx context.Context,
	reg *state.Registry,
	localID string,
	event events.Event,
	timeout time.Duration,
	jwtKey []byte,
	issuer string,
	audience string,
	certFile string,
	keyFile string,
	caFile string,
) error {
	message := ipc.Message{
		Version:   ipc.Version,
		RequestID: event.ID,
		NodeID:    event.Origin,
		Text:      event.Kind + ":" + event.Name,
	}

	if err := message.Validate(); err != nil {
		return fmt.Errorf("invalid file event: %w", err)
	}

	payload, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode peer notification: %w", err)
	}

	// Internal peer notifications use a short-lived writer token.
	now := time.Now()
	claims := jwt.MapClaims{
		"sub":  localID,
		"role": "writer",
		"iss":  issuer,
		"aud":  audience,
		"iat":  now.Unix(),
		"nbf":  now.Add(-time.Second).Unix(),
		"exp":  now.Add(time.Minute).Unix(),
	}

	peerToken, err := jwt.NewWithClaims(
		jwt.SigningMethodHS256,
		claims,
	).SignedString(jwtKey)
	if err != nil {
		return fmt.Errorf("sign peer notification token: %w", err)
	}

	peers := reg.Snapshot()
	sent := 0
	var firstErr error

	for _, peer := range peers {
		if peer.ID == localID || peer.Status == "offline" {
			continue
		}

		// Each peer must have an advertised HTTPS endpoint.
		if !config.ValidHTTPSPeerAddress(peer.HTTPAddress) {
			if firstErr == nil {
				firstErr = fmt.Errorf(
					"peer %s has an invalid HTTPS address",
					peer.ID,
				)
			}
			continue
		}

		// Verify the peer certificate against our CA and expected node name.
		tlsConfig, err := security.ClientTLS(
			certFile,
			keyFile,
			caFile,
			peer.ID,
		)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf(
					"configure mTLS for peer %s: %w",
					peer.ID,
					err,
				)
			}
			continue
		}

		transport := &http.Transport{
			TLSClientConfig: tlsConfig,
		}

		client := &http.Client{
			Transport: transport,
			Timeout:   timeout,
		}

		// HTTPAddress already contains the HTTPS scheme and port.
		url := strings.TrimRight(peer.HTTPAddress, "/") + "/v1/messages"

		req, err := http.NewRequestWithContext(
			ctx,
			http.MethodPost,
			url,
			bytes.NewReader(payload),
		)
		if err != nil {
			transport.CloseIdleConnections()

			if firstErr == nil {
				firstErr = fmt.Errorf(
					"create notification request for %s: %w",
					peer.ID,
					err,
				)
			}
			continue
		}

		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+peerToken)

		resp, err := client.Do(req)
		if err != nil {
			transport.CloseIdleConnections()

			if firstErr == nil {
				firstErr = fmt.Errorf(
					"send notification to %s: %w",
					peer.ID,
					err,
				)
			}
			continue
		}

		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		transport.CloseIdleConnections()

		if resp.StatusCode < http.StatusOK ||
			resp.StatusCode >= http.StatusMultipleChoices {
			if firstErr == nil {
				firstErr = fmt.Errorf(
					"peer %s returned HTTP status %d",
					peer.ID,
					resp.StatusCode,
				)
			}
			continue
		}

		sent++
	}

	if sent == 0 && firstErr == nil {
		log.Printf(
			"event_forward_no_peer event_id=%q origin=%q",
			event.ID,
			event.Origin,
		)
	}

	return firstErr
}

// base preserves the original five-argument interface used by the
// existing state tests. Those tests exercise the underlying handlers
// without requiring JWT authentication.
func base(
	c config.Config,
	mux *http.ServeMux,
	bus *events.Bus,
	store *storage.Store,
	maxUploadBytes int64,
) (*state.Registry, *state.Catalog, error) {
	return baseWithSecurity(
		c,
		mux,
		bus,
		store,
		maxUploadBytes,
		nil,
	)
}

// baseSecure registers the production routes with JWT authentication.
func baseSecure(
	c config.Config,
	mux *http.ServeMux,
	bus *events.Bus,
	store *storage.Store,
	maxUploadBytes int64,
	validator security.TokenValidator,
	nameLocks ...*syncstate.NameLocks,
) (*state.Registry, *state.Catalog, error) {
	return baseWithSecurity(
		c,
		mux,
		bus,
		store,
		maxUploadBytes,
		&validator,
		nameLocks...,
	)
}

// firstNameLocks returns the shared filename lock manager when supplied.
// It returns nil when the caller uses the legacy test helper.
func firstNameLocks(locks []*syncstate.NameLocks) *syncstate.NameLocks {
	if len(locks) == 0 {
		return nil
	}
	return locks[0]
}

// baseWithSecurity creates the peer registry, catalogue and HTTP endpoints.
// The Store handles file contents; the catalogue holds committed metadata.
// A nil validator is used only by the original test helper.
func baseWithSecurity(
	c config.Config,
	mux *http.ServeMux,
	bus *events.Bus,
	store *storage.Store,
	maxUploadBytes int64,
	validator *security.TokenValidator,
	nameLocks ...*syncstate.NameLocks,
) (*state.Registry, *state.Catalog, error) {
	reg := state.NewRegistry()
	cat := state.NewCatalog()
	catalogPath := ""
	if validator != nil && strings.TrimSpace(c.DataDir) == "" {
		return nil, nil, errors.New("secure catalogue requires a data directory")
	}
	if validator != nil {
		catalogPath = filepath.Join(c.DataDir, "catalog.json")
		openedCatalog, err := state.OpenCatalog(catalogPath)
		if err != nil {
			return nil, nil, err
		}
		cat = openedCatalog
	}

	// Restore committed file metadata from the recovered storage.
	storedFiles, err := store.Snapshot()
	if err != nil {
		return nil, nil, err
	}

	recoveredFiles := make([]model.FileMetadata, 0, len(storedFiles))
	previousFiles := make(map[string]model.FileMetadata)
	for _, file := range cat.Snapshot() {
		previousFiles[file.Name] = file
	}

	for _, file := range storedFiles {
		info, err := os.Stat(filepath.Join(c.DataDir, "files", file.Name))
		if err != nil {
			return nil, nil, err
		}

		metadata := model.FileMetadata{
			Name:         file.Name,
			Size:         file.Size,
			SHA256:       file.SHA256,
			ModifiedUnix: info.ModTime().Unix(),
		}

		if catalogPath != "" {
			previous, exists := previousFiles[file.Name]
			switch {
			case exists && previous.Size == file.Size &&
				previous.SHA256 == file.SHA256 &&
				previous.Version > 0 &&
				config.ValidID(previous.WriterID):
				metadata.Version = previous.Version
				metadata.WriterID = previous.WriterID
				metadata.ModifiedUnix = previous.ModifiedUnix
			case exists && previous.Version == ^uint64(0):
				return nil, nil, fmt.Errorf(
					"file version exhausted while recovering %q",
					file.Name,
				)
			case exists && previous.Version > 0:
				metadata.Version = previous.Version + 1
				metadata.WriterID = c.ID
			default:
				metadata.Version = 1
				metadata.WriterID = c.ID
			}
		}

		recoveredFiles = append(recoveredFiles, metadata)
	}

	if err := cat.Replace(recoveredFiles); err != nil {
		return nil, nil, err
	}

	// Generate a unique ID for each file event.
	var fileEventSequence atomic.Uint64

	// Publish only metadata for a file that has already been committed.
	publishFileEvent := func(
		file model.FileMetadata,
	) (string, events.Delivery, error) {
		eventID := fmt.Sprintf(
			"new-file-%d",
			fileEventSequence.Add(1),
		)

		event := events.Event{
			ID:     eventID,
			Kind:   "file.added",
			Origin: c.ID,
			Name:   file.Name,
		}

		// Return the actual delivery counts to the HTTP handler.
		delivery, err := bus.Publish(event)

		return eventID, delivery, err
	}

	// Register the status endpoint.
	statusHandler := httpapi.StatusResource(state.NewStatus())

	if validator == nil {
		mux.Handle("/v1/status", statusHandler)
	} else {
		readStatus := security.Require(*validator, "reader", statusHandler)
		writeStatus := security.Require(*validator, "writer", statusHandler)
		mux.Handle("/v1/status", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				readStatus.ServeHTTP(w, r)
			case http.MethodPost:
				writeStatus.ServeHTTP(w, r)
			default:
				statusHandler.ServeHTTP(w, r)
			}
		}))
	}

	// Register the peer registry endpoint.
	peersHandler := httpapi.Peers(reg)

	if validator == nil {
		mux.Handle("/v1/peers", peersHandler)
	} else {
		readPeers := security.Require(*validator, "reader", peersHandler)
		writePeers := security.Require(*validator, "writer", peersHandler)
		mux.Handle("/v1/peers", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				readPeers.ServeHTTP(w, r)
			case http.MethodPost:
				writePeers.ServeHTTP(w, r)
			default:
				peersHandler.ServeHTTP(w, r)
			}
		}))
	}

	// POST uploads a file through Store.Put.
	// GET returns the committed file catalogue.
	// Register the file handler with shared filename ownership when available.
	// The legacy test helper remains compatible without a lock manager.
	var filesHandler http.Handler

	if locks := firstNameLocks(nameLocks); locks != nil {
		filesHandler = httpapi.Files(
			cat,
			store,
			maxUploadBytes,
			publishFileEvent,
			httpapi.FileSyncOptions{
				NodeID:    c.ID,
				NameLocks: locks,
			},
		)
	} else {
		filesHandler = httpapi.Files(
			cat,
			store,
			maxUploadBytes,
			publishFileEvent,
		)
	}

	if validator == nil {
		// Preserve the original unauthenticated handler for the
		// existing tests that call base with five arguments.
		mux.Handle("/v1/files", filesHandler)
	} else {
		// Readers may list files, while writers may upload them.
		readFiles := security.Require(*validator, "reader", filesHandler)
		writeFiles := security.Require(*validator, "writer", filesHandler)

		mux.Handle(
			"/v1/files",
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodGet:
					readFiles.ServeHTTP(w, r)

				case http.MethodPost:
					writeFiles.ServeHTTP(w, r)

				default:
					// Preserve the original handler's response for unsupported methods.
					filesHandler.ServeHTTP(w, r)
				}
			}),
		)
	}

	return reg, cat, nil
}

// wireIPC starts the node's TCP and UDP services and owns their listeners.
// Its cleanup function cancels the services, closes their listeners and
// waits for their goroutines to finish within the supplied shutdown deadline.
func wireIPC(
	ctx context.Context,
	c config.Config,
	mux *http.ServeMux,
	peerMux *http.ServeMux,
	validator security.TokenValidator,
) (func(context.Context) error, error) {
	ctx, cancel := context.WithCancel(ctx)

	var wg sync.WaitGroup
	var closers []io.Closer
	var closeOnce sync.Once

	inbox := state.NewInbox()

	handleMessage := func(requirePeerIdentity bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				if requirePeerIdentity {
					w.Header().Set("Allow", http.MethodPost)
					httpapi.ErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
					return
				}
				httpapi.WriteJSON(w, http.StatusOK, inbox.Snapshot())

			case http.MethodPost:
				var message ipc.Message
				if err := httpapi.DecodeOne(w, r, &message); err != nil {
					httpapi.RejectInput(w, err)
					return
				}

				if err := message.Validate(); err != nil {
					httpapi.ErrorJSON(w, http.StatusBadRequest, "invalid_message")
					return
				}

				if requirePeerIdentity {
					peerID, ok := peerCertificateID(r)
					claims, hasClaims := security.ClaimsFromContext(r.Context())
					if !ok || !hasClaims || peerID != message.NodeID ||
						claims.Subject != peerID {
						httpapi.ErrorJSON(w, http.StatusForbidden, "peer_identity_mismatch")
						return
					}
				}

				added := inbox.RecordIfNew(message)

				httpapi.WriteJSON(w, http.StatusAccepted, map[string]bool{
					"accepted":  true,
					"duplicate": !added,
				})

			default:
				w.Header().Set("Allow", "GET, POST")
				httpapi.ErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
			}
		}
	}

	// Readers may retrieve messages, while writers may submit new messages.
	messagesHandler := handleMessage(false)
	readMessages := security.Require(validator, "reader", messagesHandler)
	writeMessages := security.Require(validator, "writer", messagesHandler)

	// Both listeners use the same handler and inbox.
	messageRoute := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			readMessages.ServeHTTP(w, r)

		case http.MethodPost:
			writeMessages.ServeHTTP(w, r)

		default:
			messagesHandler.ServeHTTP(w, r)
		}
	})

	// Preserve the existing public API endpoint.
	mux.Handle("/v1/messages", messageRoute)

	// Peer messages require mTLS identity to match both the message and token.
	peerMux.Handle(
		"/v1/messages",
		security.Require(validator, "writer", handleMessage(true)),
	)

	// Cancel the services and close their listeners before waiting
	// for their goroutines to finish.
	cleanup := func(shutdownCtx context.Context) error {
		var cleanupErr error

		closeOnce.Do(func() {
			cancel()

			var errs []error
			for _, closer := range closers {
				if err := closer.Close(); err != nil {
					errs = append(errs, fmt.Errorf(
						"close IPC listener: %w",
						err,
					))
				}
			}

			cleanupErr = errors.Join(errs...)
		})

		if err := waitForWorkers(shutdownCtx, &wg); err != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf(
				"wait for IPC workers: %w",
				err,
			))
		}

		return cleanupErr
	}

	// Use a bounded cleanup context if service startup fails partway through.
	cleanupAfterSetupError := func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		if err := cleanup(shutdownCtx); err != nil {
			log.Printf("IPC startup cleanup: %v", err)
		}
	}

	if c.TCP != "" {
		ln, err := net.Listen("tcp", c.TCP)
		if err != nil {
			cleanupAfterSetupError()
			return nil, err
		}

		closers = append(closers, ln)

		wg.Add(1)
		go func() {
			defer wg.Done()

			if err := ipc.ServeTCP(ctx, ln, c.ID, c.Timeout, inbox.Record); err != nil && ctx.Err() == nil {
				log.Printf("TCP service stopped: %v", err)
			}
		}()
	}

	if c.UDP != "" {
		addr, err := net.ResolveUDPAddr("udp", c.UDP)
		if err != nil {
			cleanupAfterSetupError()
			return nil, err
		}

		conn, err := net.ListenUDP("udp", addr)
		if err != nil {
			cleanupAfterSetupError()
			return nil, err
		}

		closers = append(closers, conn)

		wg.Add(1)
		go func() {
			defer wg.Done()

			if err := ipc.ServeUDP(ctx, conn, c.ID, c.Timeout, inbox.Record); err != nil && ctx.Err() == nil {
				log.Printf("UDP service stopped: %v", err)
			}
		}()
	}

	return cleanup, nil
}

func peerCertificateID(r *http.Request) (string, bool) {
	if r.TLS == nil ||
		len(r.TLS.VerifiedChains) == 0 ||
		len(r.TLS.PeerCertificates) == 0 {
		return "", false
	}

	for _, uri := range r.TLS.PeerCertificates[0].URIs {
		if uri.Scheme != "spiffe" || uri.Host != "cw2.local" ||
			uri.RawQuery != "" || uri.Fragment != "" {
			continue
		}

		id := strings.TrimPrefix(uri.Path, "/")
		if config.ValidID(id) && !strings.Contains(id, "/") {
			return id, true
		}
	}

	return "", false
}

// CheckStage validates required security material before the node starts.
func CheckStage(c config.Config) error {
	mode := strings.TrimSpace(c.SecurityMode)

	if mode == "" {
		if c.JWTKeyFile != "" || c.JWTIssuer != "" || c.JWTAudience != "" ||
			c.TLSCertFile != "" || c.TLSKeyFile != "" || c.CAFile != "" {
			return fmt.Errorf("security startup: security credentials require SECURITY_MODE=required")
		}

		// Preserve the existing credential-free lifecycle tests.
		return nil
	}

	if mode != "required" {
		return fmt.Errorf("security startup: unsupported SECURITY_MODE")
	}

	// Required mode must have complete JWT configuration.
	if strings.TrimSpace(c.JWTKeyFile) == "" ||
		strings.TrimSpace(c.JWTIssuer) == "" ||
		strings.TrimSpace(c.JWTAudience) == "" {
		return fmt.Errorf("security startup: incomplete JWT configuration")
	}

	jwtKey, err := os.ReadFile(c.JWTKeyFile)
	if err != nil {
		return fmt.Errorf("security startup: JWT key file unavailable: %w", err)
	}
	if len(jwtKey) < 32 {
		return fmt.Errorf("security startup: JWT key must contain at least 32 bytes")
	}

	// Required mode must also have a complete TLS/mTLS configuration.
	if strings.TrimSpace(c.TLSCertFile) == "" ||
		strings.TrimSpace(c.TLSKeyFile) == "" ||
		strings.TrimSpace(c.CAFile) == "" ||
		strings.TrimSpace(c.GRPC) == "" {
		return fmt.Errorf("security startup: incomplete TLS/mTLS configuration")
	}

	// The private peer listener and advertised HTTPS endpoint are mandatory.
	if strings.TrimSpace(c.PeerHTTPAddr) == "" ||
		!config.ValidHTTPSPeerAddressForID(c.PeerHTTPAdvertise, c.ID) {
		return fmt.Errorf("security startup: incomplete peer HTTPS configuration")
	}
	if !config.ValidPeerGRPCAddress(c.GRPCAdvertise, c.ID) {
		return fmt.Errorf("security startup: invalid gRPC advertised address")
	}

	// Parse the certificate, private key and CA before opening listeners.
	if _, err := security.ServerTLS(
		c.TLSCertFile,
		c.TLSKeyFile,
		c.CAFile,
		true,
	); err != nil {
		return fmt.Errorf("security startup: TLS material validation failed: %w", err)
	}

	return nil
}

// gossipTargetFromAddress accepts only an HTTPS peer endpoint on port 9444.
// The hostname is the expected SPIFFE peer identity.
func gossipTargetFromAddress(address string) (gossipTarget, error) {
	if !config.ValidHTTPSPeerAddress(address) {
		return gossipTarget{}, errors.New("invalid peer HTTPS address")
	}

	u, err := url.Parse(address)
	if err != nil {
		return gossipTarget{}, err
	}

	if u.Scheme != "https" ||
		u.User != nil ||
		u.Hostname() == "" ||
		u.Port() != "9444" ||
		(u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" ||
		u.Fragment != "" {
		return gossipTarget{}, errors.New("peer endpoint must use HTTPS port 9444")
	}

	return gossipTarget{
		id:      u.Hostname(),
		address: strings.TrimRight(address, "/"),
	}, nil
}

// gossipTargetFromAnnouncement validates a discovered candidate without
// treating it as a live member.
func gossipTargetFromAnnouncement(
	a membership.Announcement,
) (gossipTarget, error) {
	target, err := gossipTargetFromAddress(a.Address)
	if err != nil {
		return gossipTarget{}, err
	}

	if a.ID == "" || target.id != a.ID {
		return gossipTarget{}, errors.New("candidate identity does not match its address")
	}

	if !config.ValidPeerGRPCAddress(a.GRPCAddress, a.ID) {
		return gossipTarget{}, errors.New("candidate has an invalid gRPC address")
	}

	if a.Incarnation == 0 || a.Sequence == 0 {
		return gossipTarget{}, errors.New("candidate announcement has invalid sequence")
	}

	return target, nil
}

// makeWriterToken creates a short-lived token for authenticated peer requests.
func makeWriterToken(
	localID string,
	key []byte,
	issuer string,
	audience string,
) (string, error) {
	now := time.Now()

	claims := jwt.MapClaims{
		"sub":  localID,
		"role": "writer",
		"iss":  issuer,
		"aud":  audience,
		"iat":  now.Unix(),
		"nbf":  now.Add(-time.Second).Unix(),
		"exp":  now.Add(time.Minute).Unix(),
	}

	return jwt.NewWithClaims(
		jwt.SigningMethodHS256,
		claims,
	).SignedString(key)
}

// verifyGossipServerIdentity checks the authenticated server certificate's
// SPIFFE URI after the TLS connection has been established.
func verifyGossipServerIdentity(
	resp *http.Response,
	expectedID string,
) error {
	if resp == nil || resp.TLS == nil ||
		len(resp.TLS.VerifiedChains) == 0 ||
		len(resp.TLS.PeerCertificates) == 0 {
		return errors.New("peer TLS identity was not verified")
	}

	expectedURI := "spiffe://cw2.local/" + expectedID

	for _, uri := range resp.TLS.PeerCertificates[0].URIs {
		if uri.String() == expectedURI {
			return nil
		}
	}

	return errors.New("peer certificate identity does not match expected node")
}

// gossipCall exchanges one bounded announcement with a directly authenticated
// peer. The returned candidates are not accepted into live membership here.
func gossipCall(
	ctx context.Context,
	c config.Config,
	table *membership.Table,
	registry *state.Registry,
	target gossipTarget,
	jwtKey []byte,
) ([]membership.Announcement, error) {
	if table == nil || registry == nil {
		return nil, errors.New("membership table and peer registry are required")
	}

	sequence, err := table.NextSequence()
	if err != nil {
		return nil, fmt.Errorf("allocate local gossip sequence: %w", err)
	}

	announcement := membership.Announcement{
		ID:          c.ID,
		Address:     c.PeerHTTPAdvertise,
		GRPCAddress: c.GRPCAdvertise,
		Incarnation: table.Incarnation(),
		Sequence:    sequence,
	}

	payload, err := json.Marshal(announcement)
	if err != nil {
		return nil, fmt.Errorf("encode gossip announcement: %w", err)
	}

	if len(payload) > maxGossipRequestBytes {
		return nil, errors.New("gossip request exceeds size limit")
	}

	token, err := makeWriterToken(
		c.ID,
		jwtKey,
		c.JWTIssuer,
		c.JWTAudience,
	)
	if err != nil {
		return nil, fmt.Errorf("create gossip token: %w", err)
	}

	tlsConfig, err := security.ClientTLS(
		c.TLSCertFile,
		c.TLSKeyFile,
		c.CAFile,
		target.id,
	)
	if err != nil {
		return nil, fmt.Errorf("configure peer mTLS: %w", err)
	}

	transport := &http.Transport{
		TLSClientConfig: tlsConfig,
	}

	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   c.Timeout,
		CheckRedirect: func(
			req *http.Request,
			via []*http.Request,
		) error {
			return http.ErrUseLastResponse
		},
	}

	callCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	endpoint := target.address + "/v1/peer/gossip"

	req, err := http.NewRequestWithContext(
		callCtx,
		http.MethodPost,
		endpoint,
		bytes.NewReader(payload),
	)
	if err != nil {
		return nil, fmt.Errorf("create gossip request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gossip request to %s: %w", target.id, err)
	}
	defer resp.Body.Close()

	if err := verifyGossipServerIdentity(resp, target.id); err != nil {
		return nil, err
	}

	if resp.StatusCode < http.StatusOK ||
		resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(
			io.Discard,
			io.LimitReader(resp.Body, 4096),
		)
		return nil, fmt.Errorf(
			"peer %s returned HTTP %d",
			target.id,
			resp.StatusCode,
		)
	}

	body, err := io.ReadAll(
		io.LimitReader(resp.Body, maxGossipResponseBytes+1),
	)
	if err != nil {
		return nil, fmt.Errorf("read gossip response: %w", err)
	}

	if len(body) > maxGossipResponseBytes {
		return nil, errors.New("gossip response exceeds size limit")
	}

	var result gossipResponse

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&result); err != nil {
		return nil, fmt.Errorf("decode gossip response: %w", err)
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("gossip response contains trailing data")
	}

	if len(result.Candidates) > maxGossipCandidates {
		return nil, errors.New("peer returned too many gossip candidates")
	}

	// The response is accepted only after the server's mTLS identity
	// has been checked against the expected peer ID.
	if result.Announcement.ID != target.id {
		return nil, errors.New("peer announcement identity mismatch")
	}

	if _, err := gossipTargetFromAnnouncement(result.Announcement); err != nil {
		return nil, fmt.Errorf("invalid authenticated peer announcement: %w", err)
	}

	registeredPeer := model.Peer{
		ID:          result.Announcement.ID,
		HTTPAddress: result.Announcement.Address,
		GRPCAddress: result.Announcement.GRPCAddress,
		Status:      "online",
	}
	if err := registeredPeer.Validate(); err != nil {
		return nil, fmt.Errorf("invalid authenticated peer record: %w", err)
	}

	if err := table.Accept(
		result.Announcement,
		target.id,
		time.Now(),
	); err != nil {
		return nil, fmt.Errorf("accept authenticated peer announcement: %w", err)
	}

	if err := registry.Upsert(registeredPeer); err != nil {
		return nil, fmt.Errorf("register authenticated peer: %w", err)
	}

	return result.Candidates, nil
}

// gossipWorker periodically exchanges announcements with configured seeds
// and discovered peers. Candidate peers are contacted directly before their
// announcements can be accepted into live membership.
func gossipWorker(
	ctx context.Context,
	c config.Config,
	table *membership.Table,
	registry *state.Registry,
	jwtKey []byte,
) {
	queue := make([]gossipTarget, 0, maxGossipQueue)
	queued := make(map[string]bool)

	// Only enrolled peer IDs may enter the outbound gossip queue.
	allowed := make(map[string]struct{}, len(c.PeerAllowedIDs))
	for _, id := range c.PeerAllowedIDs {
		allowed[id] = struct{}{}
	}

	enqueue := func(target gossipTarget) {
		if target.id == "" || target.id == c.ID ||
			queued[target.id] ||
			len(queue) >= maxGossipQueue {
			return
		}

		if _, enrolled := allowed[target.id]; !enrolled {
			return
		}

		queue = append(queue, target)
		queued[target.id] = true
	}

	// Configured seeds are the initial bootstrap peers.
	for _, seed := range c.PeerSeeds {
		target, err := gossipTargetFromAddress(seed)
		if err != nil {
			log.Printf("gossip invalid seed: %v", err)
			continue
		}
		enqueue(target)
	}

	ticker := time.NewTicker(gossipInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		if err := expireRegisteredPeers(table, registry, time.Now()); err != nil {
			log.Printf("gossip membership expiry error: %v", err)
		}

		// Refresh known live peers as well as configured seeds.
		for _, seed := range c.PeerSeeds {
			target, err := gossipTargetFromAddress(seed)
			if err == nil {
				enqueue(target)
			}
		}

		for _, peer := range table.Snapshot() {
			target, err := gossipTargetFromAddress(peer.Address)
			if err == nil && target.id == peer.ID {
				enqueue(target)
			}
		}

		// Requeue contacted peers after this round so they are refreshed
		// on later rounds rather than repeatedly in the same round.
		processed := make([]gossipTarget, 0, maxGossipCallsPerRound)

		calls := 0
		for calls < maxGossipCallsPerRound && len(queue) > 0 {
			if ctx.Err() != nil {
				return
			}

			target := queue[0]
			queue = queue[1:]
			delete(queued, target.id)
			calls++

			candidates, err := gossipCall(
				ctx,
				c,
				table,
				registry,
				target,
				jwtKey,
			)
			if err != nil {
				log.Printf(
					"gossip peer=%s error=%v",
					target.id,
					err,
				)
			} else {
				log.Printf("gossip peer=%s accepted", target.id)

				// Discovered addresses remain candidates only.
				// Enqueue independently checks their enrolled identity.
				for _, candidate := range candidates {
					discovered, err := gossipTargetFromAnnouncement(candidate)
					if err != nil {
						continue
					}
					enqueue(discovered)
				}
			}

			processed = append(processed, target)
		}

		for _, target := range processed {
			enqueue(target)
		}
	}
}

func Wire(
	ctx context.Context,
	c config.Config,
	mux *http.ServeMux,
) (func(context.Context) error, error) {

	// Load the secret key used to verify incoming JWT signatures.
	jwtKey, err := os.ReadFile(c.JWTKeyFile)
	if err != nil {
		return nil, fmt.Errorf("load JWT key: %w", err)
	}

	// Require a sufficiently strong key before accepting signed tokens.
	if len(jwtKey) < 32 {
		return nil, fmt.Errorf("JWT key must contain at least 32 bytes")
	}

	// Ensure tokens are checked against the expected issuer and audience.
	if strings.TrimSpace(c.JWTIssuer) == "" ||
		strings.TrimSpace(c.JWTAudience) == "" {
		return nil, fmt.Errorf("JWT issuer and audience are required")
	}

	// Configure the validator with the trusted signing key and token settings.
	validator := security.TokenValidator{
		Key:      jwtKey,
		Issuer:   c.JWTIssuer,
		Audience: c.JWTAudience,
		NodeID:   c.ID,
	}

	// Create an event bus with bounded queues for local application events.
	bus, err := events.New(16)
	if err != nil {
		return nil, err
	}

	// Start both local consumers before loading the seed metadata.
	stopConsumers, err := startFileAddedConsumers(ctx, bus)
	if err != nil {
		_ = bus.Close()
		return nil, err
	}

	// Create the local file store using the configured storage directory.
	const maxUploadBytes int64 = 10 << 20

	store, err := storage.New(filepath.Join(c.DataDir, "files"), maxUploadBytes)
	if err != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		_ = stopConsumers(shutdownCtx)
		_ = bus.Close()

		return nil, fmt.Errorf("create file store: %w", err)
	}

	// Recover committed files before registering routes or starting services.
	if err := store.Recover(ctx); err != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		_ = stopConsumers(shutdownCtx)
		_ = bus.Close()

		return nil, fmt.Errorf("recover file store: %w", err)
	}

	// Load persistent peer watermarks and advance the local incarnation
	// before any network listener can advertise this node.
	peerMembership, err := membership.OpenPersistent(
		128,
		4*time.Second,
		filepath.Join(c.DataDir, "membership", "watermarks.json"),
	)
	if err != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		_ = stopConsumers(shutdownCtx)
		_ = bus.Close()

		return nil, fmt.Errorf("open persistent peer membership: %w", err)
	}

	log.Printf(
		"peer_membership node=%s incarnation=%d",
		c.ID,
		peerMembership.Incarnation(),
	)

	// Create one shared filename lock manager for local uploads and reconciliation.
	nameLocks := syncstate.NewNameLocks()

	// Create the registry and catalogue and connect the Store to the HTTP route.
	// Production routes use baseSecure so JWT protection is enabled.
	reg, cat, err := baseSecure(
		c,
		mux,
		bus,
		store,
		maxUploadBytes,
		validator,
		nameLocks,
	)
	if err != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		_ = stopConsumers(shutdownCtx)
		_ = bus.Close()

		return nil, err
	}

	// Both listeners share the same protected peer message handler.
	peerMux := http.NewServeMux()

	if err := loadSeed(cat, c.Seed); err != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		_ = stopConsumers(shutdownCtx)
		_ = bus.Close()

		return nil, fmt.Errorf("load seed metadata: %w", err)
	}

	// Start the forwarding worker after loading metadata-only seeds.
	forwardCtx, cancelForward := context.WithCancel(ctx)
	var forwardWG sync.WaitGroup

	forwardWG.Add(1)
	go func() {
		defer forwardWG.Done()

		err := bus.Forward(
			forwardCtx,
			"file.added",
			func(sendCtx context.Context, event events.Event) error {
				return forwardFileAdded(
					sendCtx,
					reg,
					c.ID,
					event,
					c.Timeout,
					jwtKey,
					c.JWTIssuer,
					c.JWTAudience,
					c.TLSCertFile,
					c.TLSKeyFile,
					c.CAFile,
				)
			},
		)

		if err != nil && forwardCtx.Err() == nil {
			log.Printf("peer forwarding stopped: %v", err)
		}
	}()

	// Start the IPC services.
	stopIPC, err := wireIPC(ctx, c, mux, peerMux, validator)
	if err != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		cancelForward()
		_ = waitForWorkers(shutdownCtx, &forwardWG)
		_ = stopConsumers(shutdownCtx)
		_ = bus.Close()

		return nil, err
	}

	// Only authenticated readers may request remote file metadata.
	// Protect remote file requests with JWT authorization and mutual TLS.
	mux.Handle(
		"/v1/remote-files",
		security.Require(
			validator,
			"reader",
			httpapi.RemoteFilesSecure(
				reg,
				c.ID,
				c.Timeout,
				c.TLSCertFile,
				c.TLSKeyFile,
				c.CAFile,
			),
		),
	)

	// Start gRPC only when its listening address is configured.
	var grpcServer *grpc.Server
	var grpcDone chan struct{}

	if c.GRPC != "" {
		// Load the server certificate and require verified client certificates.
		tlsConfig, tlsErr := security.ServerTLS(
			c.TLSCertFile,
			c.TLSKeyFile,
			c.CAFile,
			true,
		)
		if tlsErr != nil {
			shutdownCtx, shutdownCancel := context.WithTimeout(
				context.Background(),
				c.Timeout,
			)
			defer shutdownCancel()

			_ = stopIPC(shutdownCtx)
			cancelForward()
			_ = waitForWorkers(shutdownCtx, &forwardWG)
			_ = stopConsumers(shutdownCtx)
			_ = bus.Close()

			return nil, fmt.Errorf("configure gRPC mutual TLS: %w", tlsErr)
		}

		ln, listenErr := net.Listen("tcp", c.GRPC)
		if listenErr != nil {
			shutdownCtx, shutdownCancel := context.WithTimeout(
				context.Background(),
				c.Timeout,
			)
			defer shutdownCancel()

			_ = stopIPC(shutdownCtx)
			cancelForward()
			_ = waitForWorkers(shutdownCtx, &forwardWG)
			_ = stopConsumers(shutdownCtx)
			_ = bus.Close()

			return nil, listenErr
		}

		grpcServer = grpc.NewServer(
			grpc.Creds(credentials.NewTLS(tlsConfig)),
			grpc.MaxRecvMsgSize(4096),
			grpc.MaxSendMsgSize(65536),
		)

		pb.RegisterFileServiceServer(grpcServer, &rpcfiles.Service{
			NodeID:              c.ID,
			Catalog:             cat,
			RequirePeerIdentity: true,
			TokenValidator:      &validator,
		})

		grpcDone = make(chan struct{})

		go func() {
			defer close(grpcDone)

			if serveErr := grpcServer.Serve(ln); serveErr != nil && ctx.Err() == nil {
				log.Printf("gRPC stopped: %v", serveErr)
			}
		}()
	}

	// Configure the private peer HTTPS listener with mandatory client certificates.
	peerTLSConfig, err := security.ServerTLS(
		c.TLSCertFile,
		c.TLSKeyFile,
		c.CAFile,
		true,
	)
	if err != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		if grpcServer != nil {
			grpcServer.Stop()
			<-grpcDone
		}

		_ = stopIPC(shutdownCtx)
		cancelForward()
		_ = waitForWorkers(shutdownCtx, &forwardWG)
		_ = stopConsumers(shutdownCtx)
		_ = bus.Close()

		return nil, fmt.Errorf("configure peer HTTPS mutual TLS: %w", err)
	}

	// The private listener exposes peer-only endpoints.
	peerMux.HandleFunc(
		"/v1/peer/announce",
		httpapi.PeerAnnounce(reg),
	)

	peerMux.HandleFunc(
		"/v1/peer/files/{name}",
		httpapi.PeerFileTransfer(reg, store),
	)

	// Gossip requires a verified peer identity and writer authorisation.
	peerMux.Handle(
		"/v1/peer/gossip",
		security.Require(
			validator,
			"writer",
			httpapi.PeerGossip(
				peerMembership,
				reg,
				c.ID,
				c.PeerHTTPAdvertise,
				c.GRPCAdvertise,
				c.PeerAllowedIDs,
			),
		),
	)
	peerHTTPServer := &http.Server{
		Addr:              c.PeerHTTPAddr,
		Handler:           peerMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	peerListener, err := net.Listen("tcp", c.PeerHTTPAddr)
	if err != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(
			context.Background(),
			c.Timeout,
		)
		defer shutdownCancel()

		if grpcServer != nil {
			grpcServer.Stop()
			<-grpcDone
		}

		_ = stopIPC(shutdownCtx)
		cancelForward()
		_ = waitForWorkers(shutdownCtx, &forwardWG)
		_ = stopConsumers(shutdownCtx)
		_ = bus.Close()

		return nil, fmt.Errorf("listen peer HTTPS: %w", err)
	}

	peerHTTPDone := make(chan struct{})

	go func() {
		defer close(peerHTTPDone)

		if serveErr := peerHTTPServer.Serve(
			tls.NewListener(peerListener, peerTLSConfig),
		); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Printf("peer HTTPS service stopped: %v", serveErr)
		}
	}()

	log.Printf(
		"peer_https node=%s address=%s mutual_tls=required",
		c.ID,
		c.PeerHTTPAddr,
	)
	// Start bounded authenticated membership gossip.
	gossipCtx, cancelGossip := context.WithCancel(ctx)
	var gossipWG sync.WaitGroup

	gossipWG.Add(1)
	go func() {
		defer gossipWG.Done()
		gossipWorker(gossipCtx, c, peerMembership, reg, jwtKey)
	}()

	// Start bounded file reconciliation after the peer HTTPS listener is ready.
	// This starts event-triggered and periodic synchronisation with registered peers.
	stopReconciliation, err := startFileReconciliation(
		ctx,
		c,
		reg,
		cat,
		store,
		bus,
		nameLocks,
		jwtKey,
	)
	if err != nil {
		// Stop gossip if reconciliation cannot be started.
		cancelGossip()
		_ = waitForWorkers(context.Background(), &gossipWG)

		// Shut down resources already started during application initialisation.
		_ = peerHTTPServer.Close()
		_ = stopIPC(context.Background())
		cancelForward()
		_ = stopConsumers(context.Background())
		_ = bus.Close()

		return nil, fmt.Errorf("start file reconciliation: %w", err)
	}

	var cleanupOnce sync.Once
	var cleanupErr error

	// Stop all application-owned services and release their resources.
	cleanup := func(shutdownCtx context.Context) error {
		cleanupOnce.Do(func() {
			var errs []error

			// Stop the gossip worker before shutting down peer HTTPS.
			cancelGossip()
			// Stop reconciliation workers before shutting down the peer HTTPS server.
			// This allows active transfers to finish or exit through cancellation.
			if err := stopReconciliation(shutdownCtx); err != nil {
				errs = append(errs, fmt.Errorf("file reconciliation cleanup: %w", err))
			}
			if err := waitForWorkers(shutdownCtx, &gossipWG); err != nil {
				errs = append(errs, fmt.Errorf("gossip cleanup: %w", err))
			}

			// Gracefully stop the private peer HTTPS listener.
			if err := peerHTTPServer.Shutdown(shutdownCtx); err != nil {
				errs = append(errs, fmt.Errorf("peer HTTPS shutdown: %w", err))
				_ = peerHTTPServer.Close()
			}

			// Wait for the peer HTTPS serving goroutine to finish.
			select {
			case <-peerHTTPDone:
			case <-shutdownCtx.Done():
				errs = append(errs, fmt.Errorf(
					"peer HTTPS cleanup: %w",
					shutdownCtx.Err(),
				))
			}

			// Stop gRPC gracefully, forcing it to stop if the deadline expires.
			if grpcServer != nil {
				stopped := make(chan struct{})

				go func() {
					grpcServer.GracefulStop()
					close(stopped)
				}()

				select {
				case <-stopped:
				case <-shutdownCtx.Done():
					grpcServer.Stop()
					errs = append(errs, fmt.Errorf(
						"gRPC shutdown: %w",
						shutdownCtx.Err(),
					))
				}

				// Wait for the gRPC Serve goroutine within the same deadline.
				select {
				case <-grpcDone:
				case <-shutdownCtx.Done():
					errs = append(errs, fmt.Errorf(
						"gRPC cleanup: %w",
						shutdownCtx.Err(),
					))
				}
			}

			// Cancel IPC services, close listeners and wait for their workers.
			if err := stopIPC(shutdownCtx); err != nil {
				errs = append(errs, fmt.Errorf("IPC cleanup: %w", err))
			}

			// Stop peer forwarding before closing the event bus.
			cancelForward()
			if err := waitForWorkers(shutdownCtx, &forwardWG); err != nil {
				errs = append(errs, fmt.Errorf("forwarding cleanup: %w", err))
			}

			// Stop event consumers before closing the event bus.
			if err := stopConsumers(shutdownCtx); err != nil {
				errs = append(errs, fmt.Errorf("event consumer cleanup: %w", err))
			}

			if err := bus.Close(); err != nil {
				errs = append(errs, fmt.Errorf("event bus cleanup: %w", err))
			}

			cleanupErr = errors.Join(errs...)
		})

		return cleanupErr
	}

	return cleanup, nil
}
