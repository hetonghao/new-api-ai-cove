package jsplugin

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

func TestOpenDesignFirstFrame(t *testing.T) {
	var frame bytes.Buffer
	require.NoError(t, png.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	body, err := common.Marshal(map[string]any{"image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(frame.Bytes()), "model": constant.OpenDesignKlingModel, "prompt": "boat", "duration": 3})
	require.NoError(t, err)
	for _, tc := range []struct {
		name, host, status string
		calls              int
	}{
		{"ready", openDesignUploadHost, "ready", 3},
		{"foreign upload", "storage.example.org", "ready", 1},
		{"not committed", openDesignUploadHost, "pending", 3},
		{"redirect", openDesignUploadHost, "redirect", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: taskQueryRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				raw, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				response := &http.Response{StatusCode: 200, Header: make(http.Header)}
				if calls != 2 {
					require.Equal(t, "POST", r.Method)
					require.Equal(t, "Bearer fixture", r.Header.Get("Authorization"))
					require.NotEmpty(t, r.Header.Get("Idempotency-Key"))
				}
				switch calls {
				case 1:
					require.Equal(t, openDesignMedia+"/uploads", r.URL.String())
					var fields map[string]any
					require.NoError(t, common.Unmarshal(raw, &fields))
					require.Equal(t, map[string]any{"size_bytes": float64(frame.Len()), "mime_type": "image/png"}, fields)
					response.StatusCode = 201
					response.Body = io.NopCloser(strings.NewReader(`{"asset_id":"asset_1","upload_url":"https://` + tc.host + `/put?signature=private"}`))
				case 2:
					require.Equal(t, http.MethodPut, r.Method)
					require.Equal(t, frame.Bytes(), raw)
					require.Equal(t, "image/png", r.Header.Get("Content-Type"))
					require.Empty(t, r.Header.Get("Authorization"))
					response.Body = http.NoBody
					if tc.status == "redirect" {
						response.StatusCode = 307
						response.Header.Set("Location", "https://example.org/")
					}
				case 3:
					require.Equal(t, openDesignMedia+"/uploads/asset_1/commit", r.URL.String())
					response.Body = io.NopCloser(strings.NewReader(`{"asset_id":"asset_1","status":"` + tc.status + `"}`))
				default:
					t.Fatal("unexpected request")
				}
				return response, nil
			})}
			result, err := openDesignVideoBody(t.Context(), client, "Bearer fixture", bytes.NewReader(body))
			require.Equal(t, tc.calls, calls)
			if tc.name != "ready" {
				require.Error(t, err)
				require.NotContains(t, err.Error(), "private")
				return
			}
			require.NoError(t, err)
			raw, err := io.ReadAll(result)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"kling-4.5-preview","prompt":"boat","duration":3,"images":[{"asset_id":"asset_1","role":"first_frame"}]}`, string(raw))
		})
	}
}

func TestOpenDesignFrameTypes(t *testing.T) {
	var photo bytes.Buffer
	require.NoError(t, jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil))
	encoded := base64.StdEncoding.EncodeToString(photo.Bytes())
	raw, mime, err := openDesignFrame(t.Context(), "data:image/jpeg;base64,"+encoded)
	require.NoError(t, err)
	require.Equal(t, "image/jpeg", mime)
	require.Equal(t, photo.Bytes(), raw)
	for _, ref := range []string{"", "data:image/png;base64," + encoded, "data:image/jpeg;base64,AAAA", "data:image/webp;base64,AAAA", "file:///test", "http://example.org", "https://user@example.org/a"} {
		_, _, err := openDesignFrame(t.Context(), ref)
		require.Error(t, err)
	}
}
