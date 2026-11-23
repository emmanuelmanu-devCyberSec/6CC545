package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func main() {
	url := flag.String("url", "http://127.0.0.1:8081/healthz", "target URL")
	method := flag.String("method", "GET", "HTTP method")
	file := flag.String("file", "", "raw request body file")
	upload := flag.String("upload", "", "file to upload as multipart")
	media := flag.String("type", "application/json", "raw request media type")
	token := flag.String("token", "", "bearer token")
	ca := flag.String("ca", "", "CA certificate for HTTPS")
	expect := flag.Int("expect", 200, "expected HTTP status")
	flag.Parse()

	if *file != "" && *upload != "" {
		fail("use either -file or -upload, not both")
	}

	var body []byte
	var contentType string

	if *upload != "" {
		// Read the selected file before preparing the multipart request.
		data, err := os.ReadFile(*upload)
		if err != nil {
			fail(err.Error())
		}

		// Calculate SHA-256 from the original file bytes.
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])

		// Create a multipart form containing the file and its digest.
		var buffer bytes.Buffer
		writer := multipart.NewWriter(&buffer)

		// Add the file using the field name expected by the API.
		part, err := writer.CreateFormFile("file", filepath.Base(*upload))
		if err != nil {
			fail(err.Error())
		}
		if _, err := part.Write(data); err != nil {
			fail(err.Error())
		}

		// Add the SHA-256 digest using the expected form field.
		if err := writer.WriteField("sha256", digest); err != nil {
			fail(err.Error())
		}

		// Finalise the multipart form and its boundary.
		if err := writer.Close(); err != nil {
			fail(err.Error())
		}

		body = buffer.Bytes()
		contentType = writer.FormDataContentType()

		fmt.Printf("Upload: %s\nSHA-256: %s\n", filepath.Base(*upload), digest)
	} else if *file != "" {
		data, err := os.ReadFile(*file)
		if err != nil {
			fail(err.Error())
		}
		body = data
		contentType = *media
	}

	r, e := http.NewRequest(*method, *url, bytes.NewReader(body))
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}

	// Attach the bearer token only when HTTPS is being used.
	if *token != "" {
		if r.URL.Scheme != "https" {
			fail("bearer-token requests require HTTPS")
		}
		r.Header.Set("Authorization", "Bearer "+*token)
	}

	client := &http.Client{Timeout: 30 * time.Second}

	if *ca != "" {
		// Load the teaching CA certificate for server verification.
		pem, err := os.ReadFile(*ca)
		if err != nil {
			fail(err.Error())
		}

		// Trust certificates issued by the supplied CA.
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			fail("could not load CA certificate")
		}

		// Require TLS 1.2 or later and verify the server certificate.
		client.Transport = &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:    roots,
				MinVersion: tls.VersionTLS12,
			},
		}
	}

	resp, e := client.Do(r)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if e != nil || len(data) > 1<<20 {
		fmt.Fprintln(os.Stderr, "response unreadable or too large")
		os.Exit(1)
	}
	fmt.Printf("HTTP %d\nContent-Type: %s\n%s", resp.StatusCode, resp.Header.Get("Content-Type"), data)
	if resp.StatusCode != *expect {
		fmt.Fprintf(os.Stderr, "expected %d\n", *expect)
		os.Exit(1)
	}
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
