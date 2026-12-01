//go:build integration

package integration

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"hash/crc32"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/lok/pkg/lok"
)

// signedODT writes a one-paragraph ODT signed with a certificate whose
// Authority Information Access (caIssuers) URL is issuerURL. The issuer
// certificate is never shipped, so LibreOffice's signature validation looks
// for it at issuerURL.
func signedODT(t *testing.T, issuerURL string) string {
	t.Helper()

	issuerKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate issuer key: %v", err)
	}

	leafKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate leaf key: %v", err)
	}

	issuer := pkix.Name{CommonName: "lok test issuer"}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "lok test signer"},
		Issuer:                issuer,
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		BasicConstraintsValid: true,
		IssuingCertificateURL: []string{issuerURL},
	}
	parent := &x509.Certificate{Subject: issuer}

	certDER, err := x509.CreateCertificate(rand.Reader, template, parent, &leafKey.PublicKey, issuerKey)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}

	content := []byte(`<?xml version="1.0" encoding="UTF-8"?><office:document-content ` +
		`xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" ` +
		`xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" office:version="1.2">` +
		`<office:body><office:text><text:p>signed</text:p></office:text></office:body>` +
		`</office:document-content>`)
	manifest := []byte(`<?xml version="1.0" encoding="UTF-8"?><manifest:manifest ` +
		`xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.2">` +
		`<manifest:file-entry manifest:full-path="/" manifest:media-type="application/vnd.oasis.opendocument.text"/>` +
		`<manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/>` +
		`</manifest:manifest>`)

	contentDigest := sha256.Sum256(content)

	// Written in its canonical (C14N) form, so the bytes signed are the bytes
	// LibreOffice canonicalizes.
	signedInfo := `<CanonicalizationMethod Algorithm="http://www.w3.org/TR/2001/REC-xml-c14n-20010315"></CanonicalizationMethod>` +
		`<SignatureMethod Algorithm="http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"></SignatureMethod>` +
		`<Reference URI="content.xml"><DigestMethod Algorithm="http://www.w3.org/2001/04/xmlenc#sha256"></DigestMethod>` +
		`<DigestValue>` + base64.StdEncoding.EncodeToString(contentDigest[:]) + `</DigestValue></Reference>`
	signedInfoDigest := sha256.Sum256([]byte(`<SignedInfo xmlns="http://www.w3.org/2000/09/xmldsig#">` + signedInfo + `</SignedInfo>`))

	signatureValue, err := rsa.SignPKCS1v15(rand.Reader, leafKey, crypto.SHA256, signedInfoDigest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	signatures := []byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<document-signatures xmlns="urn:oasis:names:tc:opendocument:xmlns:digitalsignature:1.0">` +
		`<Signature xmlns="http://www.w3.org/2000/09/xmldsig#" Id="sig1"><SignedInfo>` + signedInfo + `</SignedInfo>` +
		`<SignatureValue>` + base64.StdEncoding.EncodeToString(signatureValue) + `</SignatureValue>` +
		`<KeyInfo><X509Data><X509IssuerSerial><X509IssuerName>CN=lok test issuer</X509IssuerName>` +
		`<X509SerialNumber>1</X509SerialNumber></X509IssuerSerial>` +
		`<X509Certificate>` + base64.StdEncoding.EncodeToString(certDER) + `</X509Certificate>` +
		`</X509Data></KeyInfo></Signature></document-signatures>`)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	// ODF requires the mimetype entry first, stored, and without a data
	// descriptor, which CreateRaw allows by taking the sizes up front.
	mimetype := []byte("application/vnd.oasis.opendocument.text")

	w, err := zw.CreateRaw(&zip.FileHeader{
		Name:               "mimetype",
		Method:             zip.Store,
		CRC32:              crc32.ChecksumIEEE(mimetype),
		CompressedSize64:   uint64(len(mimetype)),
		UncompressedSize64: uint64(len(mimetype)),
	})
	if err != nil {
		t.Fatalf("create mimetype: %v", err)
	}

	if _, err := w.Write(mimetype); err != nil {
		t.Fatalf("write mimetype: %v", err)
	}

	entries := []struct {
		name string
		body []byte
	}{
		{"content.xml", content},
		{"META-INF/manifest.xml", manifest},
		{"META-INF/documentsignatures.xml", signatures},
	}
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("create %s: %v", e.name, err)
		}

		if _, err := w.Write(e.body); err != nil {
			t.Fatalf("write %s: %v", e.name, err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	path := filepath.Join(t.TempDir(), "signed.odt")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	return path
}

// TestSignedDocumentFetchesNothing checks that validating a document's
// signature never fetches the certificates it names. NSS's own HTTP client
// would send that request around any proxy LibreOffice is configured with.
func TestSignedDocumentFetchesNothing(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	var connections atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			connections.Add(1)
			_ = conn.Close()
		}
	}()

	input := signedODT(t, fmt.Sprintf("http://%s/issuer.cer", listener.Addr()))

	assertValidPDF(t, convertFixture(t, input, lok.DefaultOptions()))

	if n := connections.Load(); n != 0 {
		t.Fatalf("converting a signed document opened %d connection(s) to the certificate's issuer URL, want 0", n)
	}
}
