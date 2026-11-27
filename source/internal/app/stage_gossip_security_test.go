package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"example.edu/6cc545/cw1/internal/config"
	"example.edu/6cc545/cw1/internal/httpapi"
	"example.edu/6cc545/cw1/internal/membership"
	"example.edu/6cc545/cw1/internal/security"
	"example.edu/6cc545/cw1/internal/state"
)

type gossipTestIdentity struct {
	certificate tls.Certificate
	certPath    string
	keyPath     string
}

func gossipTestSerial(t *testing.T) *big.Int {
	t.Helper()

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	return serial
}

func newGossipTestIdentity(
	t *testing.T,
	dir string,
	id string,
	ca *x509.Certificate,
	caKey *ecdsa.PrivateKey,
) gossipTestIdentity {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identityURI, err := url.Parse("spiffe://cw2.local/" + id)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          gossipTestSerial(t),
		Subject:               pkix.Name{CommonName: id},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{id},
		URIs:                  []*url.URL{identityURI},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, id+".crt")
	keyPath := filepath.Join(dir, id+".key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: der,
	}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: keyDER,
	}), 0600); err != nil {
		t.Fatal(err)
	}

	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	return gossipTestIdentity{
		certificate: certificate,
		certPath:    certPath,
		keyPath:     keyPath,
	}
}

func TestGossipCallAuthenticatesAndRegistersBothPeers(t *testing.T) {
	dir := t.TempDir()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber:          gossipTestSerial(t),
		Subject:               pkix.Name{CommonName: "gossip-test-ca"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caPath := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(caPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	caPool := x509.NewCertPool()
	caPool.AddCert(ca)

	nodeA := newGossipTestIdentity(t, dir, "node-a", ca, caKey)
	nodeB := newGossipTestIdentity(t, dir, "node-b", ca, caKey)

	tableA, err := membership.OpenPersistent(
		8,
		4*time.Second,
		filepath.Join(dir, "node-a", "watermarks.json"),
	)
	if err != nil {
		t.Fatal(err)
	}
	tableB, err := membership.OpenPersistent(
		8,
		4*time.Second,
		filepath.Join(dir, "node-b", "watermarks.json"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registryA := state.NewRegistry()
	registryB := state.NewRegistry()

	validator := security.TokenValidator{
		Key:      secureRouteTestKey,
		Issuer:   "test-issuer",
		Audience: "test-audience",
	}
	peerMux := http.NewServeMux()
	peerMux.Handle(
		"/v1/peer/gossip",
		security.Require(
			validator,
			"writer",
			httpapi.PeerGossip(
				tableB,
				registryB,
				"node-b",
				"https://node-b:9444",
				"node-b:9443",
				[]string{"node-a"},
			),
		),
	)

	server := httptest.NewUnstartedServer(peerMux)
	server.TLS = &tls.Config{
		Certificates: []tls.Certificate{nodeB.certificate},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    caPool,
		MinVersion:   tls.VersionTLS12,
	}
	server.StartTLS()
	defer server.Close()

	applicationConfig := config.Config{
		ID:                "node-a",
		PeerHTTPAdvertise: "https://node-a:9444",
		GRPCAdvertise:     "node-a:9443",
		Timeout:           2 * time.Second,
		TLSCertFile:       nodeA.certPath,
		TLSKeyFile:        nodeA.keyPath,
		CAFile:            caPath,
		JWTIssuer:         "test-issuer",
		JWTAudience:       "test-audience",
	}
	if _, err := gossipCall(
		context.Background(),
		applicationConfig,
		tableA,
		registryA,
		gossipTarget{id: "node-b", address: server.URL},
		secureRouteTestKey,
	); err != nil {
		t.Fatal(err)
	}

	peerAtA, err := registryA.Get("node-b")
	if err != nil {
		t.Fatal(err)
	}
	if peerAtA.Status != "online" || peerAtA.GRPCAddress != "node-b:9443" {
		t.Fatalf("registered peer at node A = %+v", peerAtA)
	}
	peerAtB, err := registryB.Get("node-a")
	if err != nil {
		t.Fatal(err)
	}
	if peerAtB.Status != "online" || peerAtB.GRPCAddress != "node-a:9443" {
		t.Fatalf("registered peer at node B = %+v", peerAtB)
	}
}
