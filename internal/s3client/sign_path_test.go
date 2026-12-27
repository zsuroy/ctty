package s3client

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/s3config"
)

// TestSignedRequestWirePathIsCanonicalURI guards a SigV4 correctness bug:
// canonicalURI signs the fully percent-encoded path, but if buildURL leaves
// url.URL.RawPath empty, Go's HTTP client puts a *differently* escaped path on
// the wire (encodePath mode keeps '+', '&', '=', ':' and '@' literal). AWS
// rebuilds the canonical request from the path it actually received, so a
// mismatch produces SignatureDoesNotMatch for perfectly ordinary object keys
// such as "report+final.pdf" or "a&b.txt".
//
// The invariant: the path sent on the wire must be byte-for-byte the path that
// was signed (canonicalURI), and must still decode back to the original key.
func TestSignedRequestWirePathIsCanonicalURI(t *testing.T) {
	keys := []string{
		"a+b.txt",
		"report+final.pdf",
		"a&b.txt",
		"a=b.txt",
		"a:b.txt",
		"a@b.txt",
		"a,b.txt",
		"a;b.txt",
		"my photo.pdf",
		"café.txt",
		"100%.txt",
		"plain.txt",
	}

	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			// Path-style keeps the bucket in the path so it is exercised too;
			// virtual-host style is covered by the second subtest below.
			client := &Client{
				endpoint:  "s3.example.com",
				useSSL:    true,
				secretKey: "secret",
				site: s3config.S3Site{
					Bucket:    "mybucket",
					PathStyle: true,
					AccessKey: "AKIDEXAMPLE",
					Region:    "us-east-1",
				},
			}

			req, err := client.newSignedRequestWithHeaders(
				context.Background(), "PUT", "mybucket", key, nil,
				strings.NewReader("payload"), "application/octet-stream", 7, "", nil,
			)
			if err != nil {
				t.Fatalf("newSignedRequest: %v", err)
			}

			wire := req.URL.EscapedPath() // exactly what Go puts on the request line
			signed := canonicalURI(req.URL)
			if wire != signed {
				t.Errorf("wire path %q != signed canonical URI %q for key %q — "+
					"SigV4 will fail with SignatureDoesNotMatch", wire, signed, key)
			}

			// The wire must still address the original object (no double-encoding).
			gotKey, err := url.PathUnescape(strings.TrimPrefix(wire, "/mybucket/"))
			if err != nil {
				t.Fatalf("unescape wire path: %v", err)
			}
			if gotKey != key {
				t.Errorf("wire path decodes to key %q, want %q", gotKey, key)
			}
		})
	}
}

// TestSignedRequestVirtualHostWirePathIsCanonicalURI covers virtual-host
// addressing (bucket in the host, only the key in the path).
func TestSignedRequestVirtualHostWirePathIsCanonicalURI(t *testing.T) {
	client := &Client{
		endpoint:  "s3.amazonaws.com",
		useSSL:    true,
		secretKey: "secret",
		site: s3config.S3Site{
			Bucket:    "mybucket",
			PathStyle: false,
			AccessKey: "AKIDEXAMPLE",
			Region:    "us-east-1",
		},
	}

	req, err := client.newSignedRequest(
		context.Background(), "GET", "mybucket", "a+b&c=d.txt", nil, nil, "", 0, "",
	)
	if err != nil {
		t.Fatalf("newSignedRequest: %v", err)
	}
	if req.URL.Host != "mybucket.s3.amazonaws.com" {
		t.Fatalf("host = %q, want virtual-host form", req.URL.Host)
	}
	if wire, signed := req.URL.EscapedPath(), canonicalURI(req.URL); wire != signed {
		t.Errorf("wire path %q != signed canonical URI %q", wire, signed)
	}
}
