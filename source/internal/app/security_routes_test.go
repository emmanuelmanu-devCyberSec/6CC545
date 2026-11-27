package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.edu/6cc545/cw1/internal/config"
	"example.edu/6cc545/cw1/internal/events"
	"example.edu/6cc545/cw1/internal/security"
	"example.edu/6cc545/cw1/internal/storage"
	jwt "github.com/golang-jwt/jwt/v5"
)

var secureRouteTestKey = []byte("secure-route-test-signing-key-with-32-bytes")

func secureRouteToken(t *testing.T, role string) string {
	t.Helper()

	now := time.Now()
	claims := jwt.MapClaims{
		"sub":  "test-user",
		"role": role,
		"iss":  "test-issuer",
		"aud":  "test-audience",
		"nbf":  now.Add(-time.Minute).Unix(),
		"exp":  now.Add(time.Minute).Unix(),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString(secureRouteTestKey)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestSecureMutatingRoutesRequireWriter(t *testing.T) {
	store, err := storage.New(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	bus, err := events.New(4)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()

	validator := security.TokenValidator{
		Key:      secureRouteTestKey,
		Issuer:   "test-issuer",
		Audience: "test-audience",
	}
	mux := http.NewServeMux()
	registry, _, err := baseSecure(
		config.Config{ID: "node-a", DataDir: t.TempDir()},
		mux,
		bus,
		store,
		1<<20,
		validator,
	)
	if err != nil {
		t.Fatal(err)
	}

	request := func(method, path, role, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+secureRouteToken(t, role))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	readerStatus := request(
		http.MethodPost,
		"/v1/status",
		"reader",
		`{"status":"degraded"}`,
	)
	if readerStatus.Code != http.StatusForbidden {
		t.Fatalf("reader status update returned %d, want 403", readerStatus.Code)
	}
	statusAfterReader := request(http.MethodGet, "/v1/status", "reader", "")
	if statusAfterReader.Code != http.StatusOK ||
		!strings.Contains(statusAfterReader.Body.String(), "healthy") {
		t.Fatalf("reader changed status: %d %s", statusAfterReader.Code, statusAfterReader.Body.String())
	}

	writerStatus := request(
		http.MethodPost,
		"/v1/status",
		"writer",
		`{"status":"degraded"}`,
	)
	if writerStatus.Code != http.StatusOK {
		t.Fatalf("writer status update returned %d: %s", writerStatus.Code, writerStatus.Body.String())
	}

	peer := `{"id":"node-b","http_address":"https://node-b:9444","grpc_address":"node-b:9443","status":"online"}`
	readerPeer := request(http.MethodPost, "/v1/peers", "reader", peer)
	if readerPeer.Code != http.StatusForbidden || len(registry.Snapshot()) != 0 {
		t.Fatalf("reader peer registration returned %d and changed registry: %s", readerPeer.Code, readerPeer.Body.String())
	}

	writerPeer := request(http.MethodPost, "/v1/peers", "writer", peer)
	if writerPeer.Code != http.StatusCreated || len(registry.Snapshot()) != 1 {
		t.Fatalf("writer peer registration returned %d: %s", writerPeer.Code, writerPeer.Body.String())
	}
}
