package cpareceipt

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
)

const (
	AuthorizationHeader = "X-AI-Cove-Billing-Authorization"
	Field               = "_ai_cove_billing_receipt"
	SSEPrefix           = ": ai-cove-billing-receipt "
	LogField            = "cpa_devin_credential_digest"
	TrustedOrigin       = "http://cpa-pro-1:8319"
	trustedAuthority    = "cpa-pro-1:8319"
	version             = "1"
)

type Challenge struct {
	key, authority, path, nonce string
	mu                          sync.Mutex
	digest                      string
	seen, invalid               bool
}

func Key() string {
	value := strings.TrimSpace(os.Getenv("CPA_DEVIN_ATTRIBUTION_KEY"))
	if len(value) < 64 || len(value) > 128 || value != strings.ToLower(value) {
		return ""
	}
	key, err := hex.DecodeString(value)
	if err != nil {
		return ""
	}
	return string(key)
}

func IsTrustedRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.URL.User != nil || req.URL.Scheme != "http" || !strings.EqualFold(req.URL.Host, trustedAuthority) ||
		(req.Host != "" && !strings.EqualFold(req.Host, trustedAuthority)) || req.Method != http.MethodPost {
		return false
	}
	path := req.URL.EscapedPath()
	return path == "/v1/responses" || path == "/v1/chat/completions"
}

func NewChallenge(req *http.Request, key string, now time.Time) *Challenge {
	if key == "" || !IsTrustedRequest(req) {
		return nil
	}
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return nil
	}
	c := &Challenge{key: key, authority: trustedAuthority, path: req.URL.EscapedPath(), nonce: hex.EncodeToString(bytes[:])}
	issued := strconv.FormatInt(now.Unix(), 10)
	req.Header.Set(AuthorizationHeader, strings.Join([]string{version, issued, c.nonce, mac(key, "request", c.authority, req.Method, c.path, issued, c.nonce)}, "."))
	return c
}

func (c *Challenge) Observe(value string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.invalid {
		return
	}
	if c.seen {
		c.invalid, c.digest = true, ""
		return
	}
	c.seen = true
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] != version || !ValidDigest(parts[1]) || !ValidDigest(parts[2]) ||
		!hmac.Equal([]byte(parts[2]), []byte(mac(c.key, "response", c.authority, c.path, c.nonce, parts[1]))) {
		c.invalid, c.digest = true, ""
		return
	}
	c.digest = parts[1]
}

func (c *Challenge) Invalidate() {
	if c != nil {
		c.mu.Lock()
		c.invalid, c.digest = true, ""
		c.mu.Unlock()
	}
}

func (c *Challenge) Digest() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.digest
}

func SanitizeJSON(body []byte, challenge *Challenge) []byte {
	doc := ojson.NewDoc(body)
	field := doc.Get(Field)
	if !field.Exists() {
		return body
	}
	value := field.String()
	count := 0
	ojson.ParseBytes(body).ForEach(func(key, _ ojson.Result) bool {
		if key.String() == Field {
			count++
		}
		return count < 2
	})
	if count != 1 || doc.Delete(Field) != nil || doc.Get(Field).Exists() {
		challenge.Invalidate()
		var fields map[string]common.RawMessage
		if common.Unmarshal(body, &fields) == nil && fields != nil {
			delete(fields, Field)
			if clean, err := common.Marshal(fields); err == nil {
				return clean
			}
		}
		return body
	}
	challenge.Observe(value)
	return doc.Bytes()
}

type JSONBody struct {
	io.ReadCloser
	Challenge *Challenge
	reader    *bytes.Reader
	err       error
}

func (b *JSONBody) Read(data []byte) (int, error) {
	if b.reader == nil && b.err == nil {
		body, err := io.ReadAll(b.ReadCloser)
		if err != nil {
			b.err = err
			b.Challenge.Invalidate()
		} else {
			b.reader = bytes.NewReader(SanitizeJSON(body, b.Challenge))
		}
	}
	if b.err != nil {
		return 0, b.err
	}
	return b.reader.Read(data)
}

func CredentialDigest(key, authIndex string) string {
	if key == "" || len(authIndex) != 16 || authIndex != strings.ToLower(authIndex) {
		return ""
	}
	if _, err := hex.DecodeString(authIndex); err != nil {
		return ""
	}
	return mac(key, "credential", trustedAuthority, authIndex)
}

func Scope(key string) string {
	if key == "" {
		return ""
	}
	return mac(key, "scope", trustedAuthority)
}

func ValidDigest(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func mac(key string, fields ...string) string {
	h := hmac.New(sha256.New, []byte(key))
	_, _ = h.Write([]byte("ai-cove-cpa-receipt-v1\x00" + strings.Join(fields, "\x00")))
	return hex.EncodeToString(h.Sum(nil))
}
