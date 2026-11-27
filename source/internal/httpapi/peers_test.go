package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"

	"example.edu/6cc545/cw1/internal/membership"
	"example.edu/6cc545/cw1/internal/model"
	"example.edu/6cc545/cw1/internal/security"
	"example.edu/6cc545/cw1/internal/state"
	"example.edu/6cc545/cw1/internal/storage"
)

func TestWeek03_PeerAPI(t *testing.T) {
	h := Peers(state.NewRegistry())
	body := `{"id":"node-b","http_address":"127.0.0.1:8082","grpc_address":"127.0.0.1:9092","status":"unknown"}`

	for _, want := range []int{201, 409} {
		r := httptest.NewRequest("POST", "/v1/peers", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")

		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)

		if w.Code != want {
			t.Fatalf("want %d got %d %s", want, w.Code, w.Body.String())
		}
	}
}

func gossipTestCertificate(t *testing.T, peerID string) *x509.Certificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate certificate key: %v", err)
	}

	peerURI, err := url.Parse("spiffe://cw2.local/" + peerID)
	if err != nil {
		t.Fatalf("parse peer URI: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: peerID,
		},
		NotBefore:   time.Now().Add(-time.Minute),
		NotAfter:    time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:        []*url.URL{peerURI},
	}

	der, err := x509.CreateCertificate(
		rand.Reader,
		template,
		template,
		&key.PublicKey,
		key,
	)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}

	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}

	return cert
}

func gossipTestToken(t *testing.T, subject, role string, key []byte) string {
	t.Helper()

	now := time.Now()

	claims := security.Claims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   subject,
			Issuer:    "cw2-lab",
			Audience:  jwt.ClaimStrings{"cw2-api"},
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute)),
			NotBefore: jwt.NewNumericDate(now.Add(-time.Minute)),
		},
	}

	token, err := jwt.NewWithClaims(
		jwt.SigningMethodHS256,
		claims,
	).SignedString(key)
	if err != nil {
		t.Fatalf("sign JWT: %v", err)
	}

	return token
}

func TestPeerGossipBindsJWTSubjectToMTLSIdentity(t *testing.T) {
	const (
		peerID  = "node-b"
		localID = "node-a"
	)

	key := []byte("local-test-only-32-byte-randomness-not-for-deployment")

	validator := security.TokenValidator{
		Key:      key,
		Issuer:   "cw2-lab",
		Audience: "cw2-api",
	}

	tests := []struct {
		name           string
		jwtSubject     string
		jwtRole        string
		allowedPeerIDs []string
		grpcAddress    string
		wantStatus     int
		wantStoredPeer bool
	}{
		{
			name:           "matching enrolled identities accepted",
			jwtSubject:     peerID,
			jwtRole:        "writer",
			allowedPeerIDs: []string{"node-b"},
			wantStatus:     http.StatusOK,
			wantStoredPeer: true,
		},
		{
			name:           "mismatched JWT and certificate identities rejected",
			jwtSubject:     "node-c",
			jwtRole:        "writer",
			allowedPeerIDs: []string{"node-b"},
			wantStatus:     http.StatusForbidden,
			wantStoredPeer: false,
		},
		{
			name:           "authenticated but unenrolled peer rejected",
			jwtSubject:     peerID,
			jwtRole:        "writer",
			allowedPeerIDs: []string{"node-c"},
			wantStatus:     http.StatusForbidden,
			wantStoredPeer: false,
		},
		{
			name:           "reader role rejected by writer endpoint",
			jwtSubject:     peerID,
			jwtRole:        "reader",
			allowedPeerIDs: []string{"node-b"},
			wantStatus:     http.StatusForbidden,
			wantStoredPeer: false,
		},
		{
			name:           "invalid gRPC endpoint rejected before membership update",
			jwtSubject:     peerID,
			jwtRole:        "writer",
			allowedPeerIDs: []string{"node-b"},
			grpcAddress:    "node-c:9443",
			wantStatus:     http.StatusBadRequest,
			wantStoredPeer: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table, err := membership.OpenPersistent(
				8,
				time.Minute,
				filepath.Join(
					t.TempDir(),
					"membership",
					"watermarks.json",
				),
			)
			if err != nil {
				t.Fatalf("open persistent membership table: %v", err)
			}

			announcement := membership.Announcement{
				ID:          peerID,
				Address:     "https://node-b:9444",
				GRPCAddress: "node-b:9443",
				Incarnation: 1,
				Sequence:    1,
			}
			if tt.grpcAddress != "" {
				announcement.GRPCAddress = tt.grpcAddress
			}

			body, err := json.Marshal(announcement)
			if err != nil {
				t.Fatalf("marshal announcement: %v", err)
			}

			cert := gossipTestCertificate(t, peerID)

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/peer/gossip",
				strings.NewReader(string(body)),
			)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(
				"Authorization",
				"Bearer "+gossipTestToken(t, tt.jwtSubject, tt.jwtRole, key),
			)

			request.TLS = &tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{cert},
				VerifiedChains:   [][]*x509.Certificate{{cert}},
			}

			registry := state.NewRegistry()
			handler := security.Require(
				validator,
				"writer",
				PeerGossip(
					table,
					registry,
					localID,
					"https://node-a:9444",
					"node-a:9443",
					tt.allowedPeerIDs,
				),
			)

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Fatalf(
					"want status %d, got %d: %s",
					tt.wantStatus,
					recorder.Code,
					recorder.Body.String(),
				)
			}

			stored := false
			for _, peer := range table.Snapshot() {
				if peer.ID == peerID {
					stored = true
					break
				}
			}

			if stored != tt.wantStoredPeer {
				t.Fatalf(
					"want peer stored=%t, got %t",
					tt.wantStoredPeer,
					stored,
				)
			}

			registered, err := registry.Get(peerID)
			if tt.wantStoredPeer {
				if err != nil {
					t.Fatalf("authenticated peer was not registered: %v", err)
				}
				if registered.Status != "online" ||
					registered.GRPCAddress != announcement.GRPCAddress {
					t.Fatalf("registered peer = %+v, want online %+v", registered, announcement)
				}
			} else if !errors.Is(err, state.ErrMissing) {
				t.Fatalf("rejected announcement changed peer registry: peer=%+v err=%v", registered, err)
			}
		})
	}
}

func TestPeerFileTransferAuthorizationAndContent(t *testing.T) {
	const (
		peerID   = "node-b"
		fileName = "report.txt"
	)

	content := []byte("verified peer transfer content")
	digest := sha256.Sum256(content)
	digestHex := hex.EncodeToString(digest[:])

	tests := []struct {
		name        string
		status      string
		includeTLS  bool
		wantStatus  int
		wantContent bool
	}{
		{
			name:       "missing verified client certificate rejected",
			includeTLS: false,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "unregistered peer rejected",
			status:     "",
			includeTLS: true,
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "offline peer rejected",
			status:     "offline",
			includeTLS: true,
			wantStatus: http.StatusForbidden,
		},
		{
			name:        "online registered peer receives verified content",
			status:      "online",
			includeTLS:  true,
			wantStatus:  http.StatusOK,
			wantContent: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, err := storage.New(t.TempDir(), 1024)
			if err != nil {
				t.Fatalf("create storage: %v", err)
			}

			_, err = store.Put(
				context.Background(),
				fileName,
				bytes.NewReader(content),
				int64(len(content)),
				digestHex,
			)
			if err != nil {
				t.Fatalf("store test file: %v", err)
			}

			registry := state.NewRegistry()

			if tt.status != "" {
				err := registry.Add(model.Peer{
					ID:          peerID,
					HTTPAddress: "127.0.0.1:8082",
					GRPCAddress: "127.0.0.1:9092",
					Status:      tt.status,
				})
				if err != nil {
					t.Fatalf("register peer: %v", err)
				}
			}

			request := httptest.NewRequest(
				http.MethodGet,
				"/v1/peer/files/"+fileName,
				nil,
			)
			request.SetPathValue("name", fileName)

			if tt.includeTLS {
				cert := gossipTestCertificate(t, peerID)
				request.TLS = &tls.ConnectionState{
					PeerCertificates: []*x509.Certificate{cert},
					VerifiedChains:   [][]*x509.Certificate{{cert}},
				}
			}

			recorder := httptest.NewRecorder()
			PeerFileTransfer(registry, store).ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Fatalf(
					"want status %d, got %d: %s",
					tt.wantStatus,
					recorder.Code,
					recorder.Body.String(),
				)
			}

			if tt.wantContent {
				if !bytes.Equal(recorder.Body.Bytes(), content) {
					t.Fatalf(
						"transferred content mismatch: got %q, want %q",
						recorder.Body.Bytes(),
						content,
					)
				}

				if recorder.Header().Get("X-Content-SHA256") != digestHex {
					t.Fatal("transferred SHA-256 header does not match stored content")
				}

				if recorder.Header().Get("X-File-Name") != fileName {
					t.Fatal("transferred filename header does not match")
				}

				if recorder.Header().Get("Content-Length") != "30" {
					t.Fatalf(
						"unexpected content length: %s",
						recorder.Header().Get("Content-Length"),
					)
				}
			} else if bytes.Contains(recorder.Body.Bytes(), content) {
				t.Fatal("rejected peer received file content")
			}
		})
	}
}
