package cpareceipt

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDevinReceiptIsBoundToOneAttemptAndRemovedBeforeJSONDelivery(t *testing.T) {
	t.Setenv("CPA_DEVIN_ATTRIBUTION_KEY", strings.Repeat("61", 32))
	key := Key()
	now := time.Unix(1796601600, 0)
	first, _ := http.NewRequest(http.MethodPost, TrustedOrigin+"/v1/responses", nil)
	second, _ := http.NewRequest(http.MethodPost, TrustedOrigin+"/v1/responses", nil)
	a, b := NewChallenge(first, key, now), NewChallenge(second, key, now)
	if a == nil || b == nil || a.nonce == b.nonce {
		t.Fatal("missing unique challenge")
	}
	digest := CredentialDigest(key, "0011223344556677")
	signature := mac(key, "response", a.authority, a.path, a.nonce, digest)
	wire := strings.Join([]string{version, digest, signature}, ".")
	body := []byte(`
{"id":"fixture","unknown":9007199254740993,"_ai_cove_billing_receipt":"` + wire + `"}`)
	clean := SanitizeJSON(body, a)
	if a.Digest() != digest || strings.Contains(string(clean), Field) || strings.Contains(string(clean), digest) ||
		!strings.Contains(string(clean), "9007199254740993") {
		t.Fatal("wrong receipt, leaked metadata or changed integer precision")
	}
	SanitizeJSON(body, b)
	if b.Digest() != "" {
		t.Fatal("receipt was reused on another attempt")
	}
	a.Observe(wire)
	if a.Digest() != "" {
		t.Fatal("duplicate receipt was accepted")
	}
	third, _ := http.NewRequest(http.MethodPost, TrustedOrigin+"/v1/responses", nil)
	c := NewChallenge(third, key, now)
	valid := strings.Join([]string{version, digest, mac(key, "response", c.authority, c.path, c.nonce, digest)}, ".")
	duplicated := []byte(`{"unknown":9007199254740993,"_ai_cove_billing_receipt":"` + valid + `","_ai_cove_billing_receipt":"forged"}`)
	clean = SanitizeJSON(duplicated, c)
	if c.Digest() != "" || strings.Contains(string(clean), Field) || !strings.Contains(string(clean), "9007199254740993") {
		t.Fatal("duplicate JSON evidence accepted, leaked or changed the numeric value")
	}
	outside, _ := http.NewRequest(http.MethodPost, "http://external.example.test/v1/responses", nil)
	outside.Host = "cpa-pro-1:8319"
	if NewChallenge(outside, key, now) != nil || outside.Header.Get(AuthorizationHeader) != "" {
		t.Fatal("untrusted target received the private header")
	}
	if CredentialDigest(strings.Repeat("b", 32), "0011223344556677") == digest {
		t.Fatal("rotated key still identifies the old pool digest")
	}
}
