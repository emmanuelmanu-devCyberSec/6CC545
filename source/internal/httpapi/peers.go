package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"example.edu/6cc545/cw1/internal/config"
	"example.edu/6cc545/cw1/internal/events"
	"example.edu/6cc545/cw1/internal/membership"
	"example.edu/6cc545/cw1/internal/model"
	"example.edu/6cc545/cw1/internal/security"
	"example.edu/6cc545/cw1/internal/state"
	"example.edu/6cc545/cw1/internal/storage"
	"example.edu/6cc545/cw1/internal/syncstate"
)

func Peers(s *state.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			WriteJSON(w, http.StatusOK, s.Snapshot())
			return
		}

		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			ErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}

		var p model.Peer
		if err := DecodeOne(w, r, &p); err != nil {
			ErrorJSON(w, http.StatusBadRequest, "invalid_request")
			return
		}

		if err := s.Add(p); err != nil {
			if errors.Is(err, state.ErrDuplicate) {
				ErrorJSON(w, http.StatusConflict, "duplicate_peer")
				return
			}

			ErrorJSON(w, http.StatusBadRequest, "invalid_peer")
			return
		}

		WriteJSON(w, http.StatusCreated, p)
	}
}

// PeerAnnounce registers a peer using a verified mutual TLS identity.
func PeerAnnounce(s *state.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			ErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}

		if r.TLS == nil ||
			len(r.TLS.VerifiedChains) == 0 ||
			len(r.TLS.PeerCertificates) == 0 {
			ErrorJSON(w, http.StatusUnauthorized, "verified_peer_certificate_required")
			return
		}

		var p model.Peer
		if err := DecodeOne(w, r, &p); err != nil {
			ErrorJSON(w, http.StatusBadRequest, "invalid_request")
			return
		}

		if err := p.Validate(); err != nil {
			ErrorJSON(w, http.StatusBadRequest, "invalid_peer")
			return
		}

		if !config.ValidHTTPSPeerAddress(p.HTTPAddress) {
			ErrorJSON(w, http.StatusBadRequest, "invalid_secure_peer_address")
			return
		}

		expectedIdentity := "spiffe://cw2.local/" + p.ID
		identityMatches := false

		for _, uri := range r.TLS.PeerCertificates[0].URIs {
			if uri.String() == expectedIdentity {
				identityMatches = true
				break
			}
		}

		if !identityMatches {
			ErrorJSON(w, http.StatusForbidden, "peer_identity_mismatch")
			return
		}

		if s == nil {
			ErrorJSON(w, http.StatusInternalServerError, "peer_registry_unavailable")
			return
		}

		if err := s.Add(p); err != nil {
			if errors.Is(err, state.ErrDuplicate) {
				ErrorJSON(w, http.StatusConflict, "duplicate_peer")
				return
			}

			ErrorJSON(w, http.StatusBadRequest, "invalid_peer")
			return
		}

		WriteJSON(w, http.StatusCreated, p)
	}
}

// PeerFileTransfer serves a stored file only to a registered, online peer
// whose verified client certificate contains its matching SPIFFE identity.
func PeerFileTransfer(
	registry *state.Registry,
	store *storage.Store,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			ErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}

		if registry == nil || store == nil {
			ErrorJSON(w, http.StatusInternalServerError, "peer_transfer_unavailable")
			return
		}

		if r.TLS == nil ||
			len(r.TLS.VerifiedChains) == 0 ||
			len(r.TLS.PeerCertificates) == 0 {
			ErrorJSON(w, http.StatusUnauthorized, "verified_peer_certificate_required")
			return
		}

		peerID := ""

		for _, uri := range r.TLS.PeerCertificates[0].URIs {
			if uri.Scheme != "spiffe" || uri.Host != "cw2.local" {
				continue
			}

			id := strings.TrimPrefix(uri.Path, "/")
			if id == "" || strings.Contains(id, "/") {
				continue
			}

			peerID = id
			break
		}

		if peerID == "" {
			ErrorJSON(w, http.StatusForbidden, "peer_identity_missing")
			return
		}

		peer, err := registry.Get(peerID)
		if err != nil {
			ErrorJSON(w, http.StatusForbidden, "peer_not_registered")
			return
		}

		if peer.Status != "online" {
			ErrorJSON(w, http.StatusForbidden, "peer_not_online")
			return
		}

		name := r.PathValue("name")
		if name == "" {
			ErrorJSON(w, http.StatusBadRequest, "file_name_required")
			return
		}

		file, metadata, err := store.Open(name)
		if err != nil {
			switch {
			case errors.Is(err, storage.ErrInvalidName):
				ErrorJSON(w, http.StatusBadRequest, "invalid_file_name")
			case errors.Is(err, os.ErrNotExist):
				ErrorJSON(w, http.StatusNotFound, "file_not_found")
			default:
				ErrorJSON(w, http.StatusInternalServerError, "file_unavailable")
			}
			return
		}
		defer file.Close()

		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(metadata.Size, 10))
		w.Header().Set("X-Content-SHA256", metadata.SHA256)
		w.Header().Set("X-File-Name", metadata.Name)
		w.WriteHeader(http.StatusOK)

		if _, err := io.Copy(w, file); err != nil {
			return
		}
	}
}

const multipartOverhead int64 = 1 << 20

// FileSyncOptions supplies the shared synchronisation ownership
// used by local uploads and reconciliation workers.
type FileSyncOptions struct {
	NodeID    string
	NameLocks *syncstate.NameLocks
}

func Files(
	c *state.Catalog,
	store *storage.Store,
	maxUploadBytes int64,
	publish func(model.FileMetadata) (string, events.Delivery, error),
	options ...FileSyncOptions,
) http.HandlerFunc {
	var syncOptions *FileSyncOptions

	if len(options) > 0 {
		syncOptions = &options[0]
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if c == nil || store == nil {
			ErrorJSON(w, http.StatusInternalServerError, "storage_not_configured")
			return
		}

		if r.Method == http.MethodGet {
			WriteJSON(w, http.StatusOK, c.Snapshot())
			return
		}

		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			ErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}

		if maxUploadBytes < 1 {
			ErrorJSON(w, http.StatusInternalServerError, "storage_not_configured")
			return
		}

		if syncOptions != nil {
			if syncOptions.NameLocks == nil || !config.ValidID(syncOptions.NodeID) {
				ErrorJSON(w, http.StatusInternalServerError, "sync_ownership_not_configured")
				return
			}
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+multipartOverhead)

		if err := r.ParseMultipartForm(1 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				ErrorJSON(w, http.StatusRequestEntityTooLarge, "upload_too_large")
				return
			}

			ErrorJSON(w, http.StatusBadRequest, "invalid_upload")
			return
		}

		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}

		files := r.MultipartForm.File["file"]
		digests := r.MultipartForm.Value["sha256"]

		if len(files) != 1 || len(digests) != 1 {
			ErrorJSON(w, http.StatusBadRequest, "file_and_sha256_required")
			return
		}

		uploaded := files[0]

		if uploaded.Size > maxUploadBytes {
			ErrorJSON(w, http.StatusRequestEntityTooLarge, "upload_too_large")
			return
		}

		file, err := uploaded.Open()
		if err != nil {
			ErrorJSON(w, http.StatusBadRequest, "invalid_upload")
			return
		}
		defer file.Close()

		// Acquire the shared per-name lock before checking the current version.
		// The lock remains held until the file and catalogue metadata are updated.
		var release func()

		if syncOptions != nil {
			release, err = syncOptions.NameLocks.Acquire(
				r.Context(),
				uploaded.Filename,
			)
			if err != nil {
				if errors.Is(err, storage.ErrInvalidName) {
					ErrorJSON(w, http.StatusBadRequest, "invalid_file_name")
				} else {
					ErrorJSON(w, http.StatusRequestTimeout, "upload_cancelled")
				}
				return
			}
			defer release()
		}

		// Read the current catalogue after acquiring ownership of this name.
		current := c.Snapshot()
		version := uint64(0)
		writerID := ""

		for _, existing := range current {
			if existing.Name == uploaded.Filename {
				version = existing.Version
				break
			}
		}

		if syncOptions != nil {
			if version == ^uint64(0) {
				ErrorJSON(w, http.StatusConflict, "file_version_exhausted")
				return
			}

			version++
			if version == 0 {
				version = 1
			}
			writerID = syncOptions.NodeID
		}

		// Store.Put verifies the exact size and digest before committing.
		stored, err := store.Put(
			r.Context(),
			uploaded.Filename,
			file,
			uploaded.Size,
			digests[0],
		)
		if err != nil {
			switch {
			case errors.Is(err, storage.ErrTooLarge):
				ErrorJSON(w, http.StatusRequestEntityTooLarge, "upload_too_large")
			case errors.Is(err, storage.ErrInvalidName),
				errors.Is(err, storage.ErrIntegrity):
				ErrorJSON(w, http.StatusBadRequest, "file_verification_failed")
			default:
				ErrorJSON(w, http.StatusInternalServerError, "file_storage_failed")
			}
			return
		}

		metadata := model.FileMetadata{
			Name:         stored.Name,
			Size:         stored.Size,
			SHA256:       stored.SHA256,
			ModifiedUnix: time.Now().Unix(),
			Version:      version,
			WriterID:     writerID,
		}

		// Atomically insert or replace the metadata after the file is committed.
		catalogueErr := c.Upsert(metadata)

		if catalogueErr != nil {
			ErrorJSON(w, http.StatusInternalServerError, "catalogue_persistence_failed")
			return
		}

		// Publish only after the content and catalogue metadata are committed.
		var eventID string
		var delivery events.Delivery
		var publishErr error

		if publish != nil {
			eventID, delivery, publishErr = publish(metadata)
		} else {
			publishErr = errors.New("event publisher unavailable")
		}

		response := map[string]any{
			"file":      metadata,
			"event_id":  eventID,
			"delivered": delivery.Delivered,
			"dropped":   delivery.Dropped,
		}

		if publishErr != nil {
			response["event_published"] = false
			response["event_error"] = publishErr.Error()
		} else {
			response["event_published"] = true
		}

		WriteJSON(w, http.StatusCreated, response)
	}
}

const (
	maxGossipRequestBytes  = 64 << 10
	maxGossipResponseBytes = 64 << 10
	maxGossipCandidates    = 32
)

// PeerGossip accepts an announcement from an enrolled, directly authenticated
// peer and returns this node's announcement plus bounded enrolled peer candidates.
func PeerGossip(
	table *membership.Table,
	registry *state.Registry,
	localID string,
	localAddress string,
	localGRPCAddress string,
	allowedPeerIDs []string,
) http.HandlerFunc {
	allowed := make(map[string]struct{}, len(allowedPeerIDs))
	for _, id := range allowedPeerIDs {
		allowed[id] = struct{}{}
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			ErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}

		if table == nil || registry == nil {
			ErrorJSON(w, http.StatusInternalServerError, "membership_unavailable")
			return
		}

		if !config.ValidHTTPSPeerAddressForID(localAddress, localID) ||
			!config.ValidPeerGRPCAddress(localGRPCAddress, localID) {
			ErrorJSON(w, http.StatusInternalServerError, "local_peer_configuration_invalid")
			return
		}

		if len(allowed) == 0 {
			ErrorJSON(w, http.StatusInternalServerError, "peer_allow_list_unavailable")
			return
		}

		if r.TLS == nil ||
			len(r.TLS.VerifiedChains) == 0 ||
			len(r.TLS.PeerCertificates) == 0 {
			ErrorJSON(w, http.StatusUnauthorized, "verified_peer_certificate_required")
			return
		}

		authenticatedID := ""

		for _, uri := range r.TLS.PeerCertificates[0].URIs {
			if uri.Scheme != "spiffe" || uri.Host != "cw2.local" {
				continue
			}

			id := strings.TrimPrefix(uri.Path, "/")
			if id == "" || strings.Contains(id, "/") {
				continue
			}

			authenticatedID = id
			break
		}

		if authenticatedID == "" {
			ErrorJSON(w, http.StatusForbidden, "peer_identity_missing")
			return
		}

		claims, ok := security.ClaimsFromContext(r.Context())
		if !ok || claims.Subject != authenticatedID {
			ErrorJSON(w, http.StatusForbidden, "peer_authentication_identity_mismatch")
			return
		}

		if _, enrolled := allowed[authenticatedID]; !enrolled {
			ErrorJSON(w, http.StatusForbidden, "peer_not_enrolled")
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxGossipRequestBytes)
		defer r.Body.Close()

		var announcement membership.Announcement

		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()

		if err := decoder.Decode(&announcement); err != nil {
			ErrorJSON(w, http.StatusBadRequest, "invalid_announcement")
			return
		}

		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			ErrorJSON(w, http.StatusBadRequest, "invalid_announcement")
			return
		}

		announcedPeer := model.Peer{
			ID:          announcement.ID,
			HTTPAddress: announcement.Address,
			GRPCAddress: announcement.GRPCAddress,
			Status:      "online",
		}
		if !config.ValidHTTPSPeerAddressForID(
			announcement.Address,
			announcement.ID,
		) || !config.ValidPeerGRPCAddress(
			announcement.GRPCAddress,
			announcement.ID,
		) {
			ErrorJSON(w, http.StatusBadRequest, "invalid_announcement_address")
			return
		}
		if err := announcedPeer.Validate(); err != nil {
			ErrorJSON(w, http.StatusBadRequest, "invalid_announcement")
			return
		}

		if err := table.Accept(announcement, authenticatedID, time.Now()); err != nil {
			switch {
			case errors.Is(err, membership.ErrIdentity):
				ErrorJSON(w, http.StatusForbidden, "peer_identity_mismatch")
			case errors.Is(err, membership.ErrReplay):
				ErrorJSON(w, http.StatusConflict, "stale_announcement")
			case errors.Is(err, membership.ErrCapacity):
				ErrorJSON(w, http.StatusServiceUnavailable, "membership_capacity_reached")
			default:
				ErrorJSON(w, http.StatusBadRequest, "invalid_announcement")
			}
			return
		}

		if err := registry.Upsert(announcedPeer); err != nil {
			ErrorJSON(w, http.StatusInternalServerError, "peer_registry_update_failed")
			return
		}

		sequence, err := table.NextSequence()
		if err != nil {
			ErrorJSON(w, http.StatusInternalServerError, "sequence_unavailable")
			return
		}

		localAnnouncement := membership.Announcement{
			ID:          localID,
			Address:     localAddress,
			GRPCAddress: localGRPCAddress,
			Incarnation: table.Incarnation(),
			Sequence:    sequence,
		}

		snapshot := table.Snapshot()
		candidates := make([]membership.Announcement, 0, maxGossipCandidates)

		for _, peer := range snapshot {
			if peer.ID == authenticatedID {
				continue
			}

			if _, enrolled := allowed[peer.ID]; !enrolled {
				continue
			}

			if len(candidates) >= maxGossipCandidates {
				break
			}

			candidates = append(candidates, peer.Announcement)
		}

		response := struct {
			Announcement membership.Announcement   `json:"announcement"`
			Candidates   []membership.Announcement `json:"candidates"`
		}{
			Announcement: localAnnouncement,
			Candidates:   candidates,
		}

		payload, err := json.Marshal(response)
		if err != nil {
			ErrorJSON(w, http.StatusInternalServerError, "gossip_response_failed")
			return
		}

		if len(payload) > maxGossipResponseBytes {
			ErrorJSON(w, http.StatusInternalServerError, "gossip_response_too_large")
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}
}
