package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"example.edu/6cc545/cw1/internal/config"
	"example.edu/6cc545/cw1/internal/ipc"
	"example.edu/6cc545/cw1/internal/security"
	jwt "github.com/golang-jwt/jwt/v5"
)

var peerMessageTestKey = []byte("peer-message-test-signing-key-with-32-bytes")

func peerMessageTestToken(t *testing.T, subject string) string {
	t.Helper()

	now := time.Now()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":  subject,
		"role": "writer",
		"iss":  "test-issuer",
		"aud":  "test-audience",
		"nbf":  now.Add(-time.Minute).Unix(),
		"exp":  now.Add(time.Minute).Unix(),
	}).SignedString(peerMessageTestKey)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func peerMessageTestRequest(t *testing.T, nodeID, certificateID string) *http.Request {
	t.Helper()

	uri, err := url.Parse("spiffe://cw2.local/" + certificateID)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{URIs: []*url.URL{uri}}

	body, err := json.Marshal(ipc.Message{
		Version:   ipc.Version,
		RequestID: "test-request",
		NodeID:    nodeID,
		Text:      "test",
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/messages",
		strings.NewReader(string(body)),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+peerMessageTestToken(t, certificateID))
	req.TLS = &tls.ConnectionState{
		VerifiedChains:   [][]*x509.Certificate{{cert}},
		PeerCertificates: []*x509.Certificate{cert},
	}
	return req
}

func TestPeerMessageRequiresMatchingCertificateAndTokenIdentity(t *testing.T) {
	publicMux := http.NewServeMux()
	peerMux := http.NewServeMux()
	validator := security.TokenValidator{
		Key:      peerMessageTestKey,
		Issuer:   "test-issuer",
		Audience: "test-audience",
	}

	stop, err := wireIPC(
		context.Background(),
		config.Config{ID: "node-b", Timeout: time.Second},
		publicMux,
		peerMux,
		validator,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := stop(ctx); err != nil {
			t.Errorf("stop IPC handlers: %v", err)
		}
	}()

	valid := httptest.NewRecorder()
	peerMux.ServeHTTP(
		valid,
		peerMessageTestRequest(t, "node-a", "node-a"),
	)
	if valid.Code != http.StatusAccepted {
		t.Fatalf("valid peer message returned %d: %s", valid.Code, valid.Body.String())
	}

	mismatched := httptest.NewRecorder()
	peerMux.ServeHTTP(
		mismatched,
		peerMessageTestRequest(t, "node-b", "node-a"),
	)
	if mismatched.Code != http.StatusForbidden {
		t.Fatalf("mismatched peer message returned %d: %s", mismatched.Code, mismatched.Body.String())
	}

	readerToken := peerMessageTestToken(t, "reader-user")
	reader := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	reader.Header.Set("Authorization", "Bearer "+readerToken)
	response := httptest.NewRecorder()
	publicMux.ServeHTTP(response, reader)
	if response.Code != http.StatusOK {
		t.Fatalf("read inbox returned %d: %s", response.Code, response.Body.String())
	}

	var messages []ipc.Message
	if err := json.Unmarshal(response.Body.Bytes(), &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].NodeID != "node-a" {
		t.Fatalf("spoofed message was recorded: %+v", messages)
	}
}
