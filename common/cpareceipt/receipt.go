package cpareceipt

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
)

const (
	AuthorizationHeader = "X-AI-Cove-Billing-Authorization"
	Field               = "_ai_cove_billing_receipt"
	trustedAuthority    = "cpa-pro-1:8319"
)

func IsDevinRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.URL.User != nil || req.URL.Scheme != "http" || !strings.EqualFold(req.URL.Host, trustedAuthority) ||
		(req.Host != "" && !strings.EqualFold(req.Host, trustedAuthority)) || req.Method != http.MethodPost {
		return false
	}
	path := req.URL.EscapedPath()
	return path == "/v1/responses" || path == "/v1/chat/completions"
}

func SanitizeJSON(body []byte) []byte {
	doc := ojson.NewDoc(body)
	field := doc.Get(Field)
	if !field.Exists() {
		return body
	}
	count := 0
	ojson.ParseBytes(body).ForEach(func(key, _ ojson.Result) bool {
		if key.String() == Field {
			count++
		}
		return count < 2
	})
	if count != 1 || doc.Delete(Field) != nil || doc.Get(Field).Exists() {
		var fields map[string]common.RawMessage
		if common.Unmarshal(body, &fields) == nil && fields != nil {
			delete(fields, Field)
			if clean, err := common.Marshal(fields); err == nil {
				return clean
			}
		}
		return body
	}
	return doc.Bytes()
}

type JSONBody struct {
	io.ReadCloser
	reader *bytes.Reader
	err    error
}

func (b *JSONBody) Read(data []byte) (int, error) {
	if b.reader == nil && b.err == nil {
		body, err := io.ReadAll(b.ReadCloser)
		if err != nil {
			b.err = err
		} else {
			b.reader = bytes.NewReader(SanitizeJSON(body))
		}
	}
	if b.err != nil {
		return 0, b.err
	}
	return b.reader.Read(data)
}
