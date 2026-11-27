//go:build acceptance

package rpcfiles

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	pb "example.edu/6cc545/cw1/api/files/v1"
	"example.edu/6cc545/cw1/internal/security"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

func writePeerCertificateFixture(
	t *testing.T,
	root string,
	id string,
	ca *x509.Certificate,
	caKey *ecdsa.PrivateKey,
) (string, string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	uri, err := url.Parse("spiffe://cw2.local/" + id)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	if serial.Sign() == 0 {
		serial.SetInt64(1)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: id},
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(time.Hour),
		DNSNames:     []string{id},
		URIs:         []*url.URL{uri},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}

	certPath := filepath.Join(root, id+".crt")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certPath, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(root, id+".key")
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(keyPath, keyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestFetchSecureUsesMTLSAndPerCallJWT(t *testing.T) {
	root := t.TempDir()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(root, "ca.crt")
	if err := os.WriteFile(
		caPath,
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	serverCert, serverKey := writePeerCertificateFixture(t, root, "node-b", ca, caKey)
	clientCert, clientKey := writePeerCertificateFixture(t, root, "node-a", ca, caKey)
	serverTLS, err := security.ServerTLS(serverCert, serverKey, caPath, true)
	if err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(serverTLS)))
	pb.RegisterFileServiceServer(server, &Service{
		NodeID:              "node-b",
		Catalog:             identityTestCatalog{},
		RequirePeerIdentity: true,
		TokenValidator:      identityTestValidator(),
	})
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- server.Serve(listener)
	}()
	defer func() {
		server.Stop()
		_ = listener.Close()
		<-serveDone
	}()

	address := listener.Addr().String()
	token := "Bearer " + identityTestToken(t, "reader")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	response, err := FetchSecure(
		ctx,
		address,
		"node-a",
		3*time.Second,
		clientCert,
		clientKey,
		caPath,
		"node-b",
		token,
	)
	if err != nil {
		t.Fatalf("verified mTLS call with reader token failed: %v", err)
	}
	if response.GetNodeId() != "node-b" {
		t.Fatalf("response node ID = %q, want node-b", response.GetNodeId())
	}

	_, err = FetchSecure(
		ctx,
		address,
		"node-b",
		3*time.Second,
		clientCert,
		clientKey,
		caPath,
		"node-b",
		token,
	)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("requester/certificate mismatch returned %v, want PermissionDenied", err)
	}

	_, err = FetchSecure(
		ctx,
		address,
		"node-a",
		3*time.Second,
		clientCert,
		clientKey,
		caPath,
		"node-b",
		"Bearer "+identityTestToken(t, "administrator"),
	)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("unsupported token role returned %v, want Unauthenticated", err)
	}
}
