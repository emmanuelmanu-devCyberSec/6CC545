//go:build acceptance

package rpcfiles

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/url"
	"testing"
	"time"

	pb "example.edu/6cc545/cw1/api/files/v1"
	"example.edu/6cc545/cw1/internal/model"
	"example.edu/6cc545/cw1/internal/security"
	jwt "github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

var identityTestKey = []byte("identity-test-signing-key-with-32-bytes")
var identityTestTime = time.Unix(1800000000, 0)

// identityTestCatalog provides a catalogue for the service acceptance tests.
type identityTestCatalog struct{}

func (identityTestCatalog) Snapshot() []model.FileMetadata {
	return []model.FileMetadata{}
}

// identityTestContext creates a peer context representing a TLS connection.
// The verified-chain field represents a certificate already verified by TLS.
func identityTestContext(uri string, verified bool) context.Context {
	certificate := &x509.Certificate{}

	if uri != "" {
		parsedURI, err := url.Parse(uri)
		if err != nil {
			panic(err)
		}
		certificate.URIs = []*url.URL{parsedURI}
	}

	state := tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{certificate},
	}

	if verified {
		state.VerifiedChains = [][]*x509.Certificate{{certificate}}
	}

	tlsInfo := credentials.TLSInfo{State: state}

	return peer.NewContext(context.Background(), &peer.Peer{
		AuthInfo: tlsInfo,
	})
}

func identityTestValidator() *security.TokenValidator {
	return &security.TokenValidator{
		Key:      identityTestKey,
		Issuer:   "cw2-lab",
		Audience: "cw2-api",
		Now:      func() time.Time { return identityTestTime },
	}
}

func identityTestToken(t *testing.T, role string) string {
	t.Helper()

	claims := jwt.MapClaims{
		"sub":  "test-user",
		"role": role,
		"iss":  "cw2-lab",
		"aud":  "cw2-api",
		"nbf":  identityTestTime.Add(-time.Minute).Unix(),
		"exp":  identityTestTime.Add(time.Minute).Unix(),
	}

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString(identityTestKey)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func identityTestContextWithToken(t *testing.T, uri string, verified bool, role string) context.Context {
	t.Helper()

	ctx := identityTestContext(uri, verified)
	return metadata.NewIncomingContext(
		ctx,
		metadata.Pairs("authorization", "Bearer "+identityTestToken(t, role)),
	)
}

// TestListFilesAcceptsMatchingCertificateIdentity checks that a verified
// certificate with the matching node identity is accepted.
func TestListFilesAcceptsMatchingCertificateIdentity(t *testing.T) {
	service := &Service{
		NodeID:              "node-b",
		Catalog:             identityTestCatalog{},
		RequirePeerIdentity: true,
		TokenValidator:      identityTestValidator(),
	}

	ctx := identityTestContextWithToken(
		t,
		"spiffe://cw2.local/node-a",
		true,
		"reader",
	)

	response, err := service.ListFiles(ctx, &pb.ListFilesRequest{
		RequesterId: "node-a",
	})

	if err != nil {
		t.Fatalf("expected matching identity to be accepted, got: %v", err)
	}

	if response == nil || response.GetNodeId() != "node-b" {
		t.Fatalf("unexpected response: %+v", response)
	}
}

// TestListFilesRejectsMismatchedCertificateIdentity checks that a requester
// cannot claim a node ID different from the certificate identity.
func TestListFilesRejectsMismatchedCertificateIdentity(t *testing.T) {
	service := &Service{
		NodeID:              "node-b",
		Catalog:             identityTestCatalog{},
		RequirePeerIdentity: true,
		TokenValidator:      identityTestValidator(),
	}

	ctx := identityTestContextWithToken(
		t,
		"spiffe://cw2.local/node-b",
		true,
		"reader",
	)

	_, err := service.ListFiles(ctx, &pb.ListFilesRequest{
		RequesterId: "node-a",
	})

	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied, got: %v", err)
	}
}

// TestListFilesRejectsMissingPeerCertificate checks that requests without
// TLS peer credentials cannot access the protected service.
func TestListFilesRejectsMissingPeerCertificate(t *testing.T) {
	service := &Service{
		NodeID:              "node-b",
		Catalog:             identityTestCatalog{},
		RequirePeerIdentity: true,
		TokenValidator:      identityTestValidator(),
	}

	ctx := metadata.NewIncomingContext(
		context.Background(),
		metadata.Pairs("authorization", "Bearer "+identityTestToken(t, "reader")),
	)
	_, err := service.ListFiles(ctx, &pb.ListFilesRequest{
		RequesterId: "node-a",
	})

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated, got: %v", err)
	}
}

// TestListFilesRejectsUnverifiedPeerCertificate checks that a certificate
// without a verified chain is not accepted.
func TestListFilesRejectsUnverifiedPeerCertificate(t *testing.T) {
	service := &Service{
		NodeID:              "node-b",
		Catalog:             identityTestCatalog{},
		RequirePeerIdentity: true,
		TokenValidator:      identityTestValidator(),
	}

	ctx := identityTestContextWithToken(
		t,
		"spiffe://cw2.local/node-a",
		false,
		"reader",
	)

	_, err := service.ListFiles(ctx, &pb.ListFilesRequest{
		RequesterId: "node-a",
	})

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated, got: %v", err)
	}
}

func TestListFilesRejectsMissingPerCallToken(t *testing.T) {
	service := &Service{
		NodeID:              "node-b",
		Catalog:             identityTestCatalog{},
		RequirePeerIdentity: true,
		TokenValidator:      identityTestValidator(),
	}

	ctx := identityTestContext("spiffe://cw2.local/node-a", true)
	_, err := service.ListFiles(ctx, &pb.ListFilesRequest{
		RequesterId: "node-a",
	})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated without an RPC token, got: %v", err)
	}
}

func TestListFilesAllowsWriterTokenForRead(t *testing.T) {
	service := &Service{
		NodeID:              "node-b",
		Catalog:             identityTestCatalog{},
		RequirePeerIdentity: true,
		TokenValidator:      identityTestValidator(),
	}

	ctx := identityTestContextWithToken(
		t,
		"spiffe://cw2.local/node-a",
		true,
		"writer",
	)
	if _, err := service.ListFiles(ctx, &pb.ListFilesRequest{
		RequesterId: "node-a",
	}); err != nil {
		t.Fatalf("writer should be permitted to read: %v", err)
	}
}
