package jsplugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const openDesignMedia = "https://amr-link.open-design.ai/api/v1/media"
const openDesignUploadHost = "refly-prod-vela-media.s3.us-east-1.amazonaws.com"

var openDesignAssetID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,256}$`)

// Driver hooks cannot write to object storage. Only stage images
// after billing and egress checks, before the single billable submission.
func openDesignVideoBody(ctx context.Context, client *http.Client, auth string, body io.Reader) (io.Reader, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var fields map[string]any
	if body == nil || common.DecodeJson(body, &fields) != nil || fields["model"] != constant.OpenDesignKlingModel || auth == "" {
		return nil, errors.New("invalid OpenDesign video request")
	}
	images, _ := fields["images"].([]any)
	// Version 1.1 sends the video image as a single image.
	if ref, ok := fields["image"].(string); ok && len(images) == 0 {
		images = []any{map[string]any{"image": ref, "role": "first_frame"}}
		delete(fields, "image")
	}
	if len(images) == 0 || len(images) > 9 {
		return nil, errors.New("invalid OpenDesign image count")
	}
	for _, item := range images {
		img, ok := item.(map[string]any)
		if !ok {
			return nil, errors.New("invalid OpenDesign image")
		}
		ref, _ := img["image"].(string)
		data, mimeType, err := openDesignFrame(ctx, ref)
		if err != nil {
			return nil, err
		}
		id, err := uploadOpenDesignAsset(ctx, client, auth, data, mimeType)
		if err != nil {
			return nil, err
		}
		delete(img, "image")
		img["asset_id"] = id
	}
	fields["images"] = images
	encoded, err := common.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(encoded), nil
}

func uploadOpenDesignAsset(ctx context.Context, client *http.Client, auth string, data []byte, mimeType string) (string, error) {
	var upload struct {
		ID  string `json:"asset_id"`
		URL string `json:"upload_url"`
	}
	if err := openDesignRequest(ctx, client, http.MethodPost, openDesignMedia+"/uploads", auth, "application/json",
		map[string]any{"mime_type": mimeType, "size_bytes": len(data)}, &upload); err != nil {
		return "", err
	}
	target, err := url.Parse(upload.URL)
	if err != nil || target.Scheme != "https" || target.Host != openDesignUploadHost || target.User != nil || target.Fragment != "" || !openDesignAssetID.MatchString(upload.ID) {
		return "", errors.New("invalid OpenDesign upload destination")
	}
	if err := openDesignRequest(ctx, client, http.MethodPut, upload.URL, "", mimeType, data, nil); err != nil {
		return "", err
	}
	var committed struct {
		ID     string `json:"asset_id"`
		Status string `json:"status"`
	}
	if err := openDesignRequest(ctx, client, http.MethodPost, openDesignMedia+"/uploads/"+upload.ID+"/commit", auth, "application/json", struct{}{}, &committed); err != nil {
		return "", err
	}
	if committed.ID != upload.ID || committed.Status != "ready" {
		return "", errors.New("OpenDesign video image is not ready")
	}
	return upload.ID, nil
}

func openDesignFrame(ctx context.Context, ref string) ([]byte, string, error) {
	limit := min(maxInlineFileBytes(), int64(30<<20))
	var reader io.Reader
	var declared string
	if strings.HasPrefix(ref, "data:") {
		prefix, raw, ok := strings.Cut(ref, ",")
		if !ok || (prefix != "data:image/jpeg;base64" && prefix != "data:image/png;base64") {
			return nil, "", errors.New("expected a JPEG or PNG video image")
		}
		declared = strings.TrimSuffix(strings.TrimPrefix(prefix, "data:"), ";base64")
		reader = base64.NewDecoder(base64.StdEncoding, strings.NewReader(raw))
	} else {
		policy := system_setting.GetFetchSetting()
		if !policy.EnableSSRFProtection || policy.AllowPrivateIp || !policy.ApplyIPFilterForDomain {
			return nil, "", errors.New("use an inline video image when public URL protection is unavailable")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
		if err != nil || req.URL.Scheme != "https" || req.URL.Host == "" || req.URL.User != nil || service.ValidateSSRFProtectedFetchURL(ref) != nil {
			return nil, "", errors.New("invalid video image URL")
		}
		client := *service.GetSSRFProtectedHTTPClient()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", errors.New("video image download failed")
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
			return nil, "", errors.New("video image unavailable or too large")
		}
		reader = resp.Body
	}
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, "", errors.New("invalid or oversized video image")
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(data))
	mimeType := "image/" + format
	if err != nil || (format != "jpeg" && format != "png") || (declared != "" && mimeType != declared) {
		return nil, "", errors.New("video image must be JPEG or PNG")
	}
	return data, mimeType, nil
}

func openDesignRequest(ctx context.Context, client *http.Client, method, target, auth, mimeType string, input, output any) error {
	data, raw := input.([]byte)
	if !raw {
		var err error
		data, err = common.Marshal(input)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(data))
	if err != nil {
		return errors.New("invalid OpenDesign upload request")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
		req.Header.Set("Idempotency-Key", common.GetUUID())
	}
	req.Header.Set("Content-Type", mimeType)
	req.Header.Set("User-Agent", "AI-Cove/1.0")
	bounded := *client
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := bounded.Do(req)
	if err != nil {
		return errors.New("OpenDesign video image transfer failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("OpenDesign video image %s returned HTTP %d", method, resp.StatusCode)
	}
	if output != nil && common.DecodeJson(io.LimitReader(resp.Body, 64<<10), output) != nil {
		return errors.New("invalid OpenDesign upload response")
	}
	return nil
}
