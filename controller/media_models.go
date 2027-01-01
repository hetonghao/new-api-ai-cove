package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

const mediaPolicyMaxBodyBytes = 1 << 20

var mediaOperationMediaType = map[string]string{
	"text_to_image":  "image",
	"image_to_image": "image",
	"text_to_video":  "video",
	"image_to_video": "video",
}

var mediaDefaultOperation = map[string]string{
	"image": "text_to_image",
	"video": "text_to_video",
}

type mediaAvailabilityWire struct {
	Routable bool   `json:"routable"`
	Health   string `json:"health"`
}

type mediaCatalogItem struct {
	ID            string                           `json:"id"`
	Type          string                           `json:"type"`
	Operations    map[string]mediaCatalogOperation `json:"operations"`
	Availability  mediaAvailabilityWire            `json:"availability"`
	SelectionHint string                           `json:"selection_hint,omitempty"`
}

// Catalog hints describe a request the client can encode. They do not change
// the persisted admin policy, channel filters or upstream validation.
type mediaCatalogOperation struct {
	Protocol   string                           `json:"protocol"`
	Path       string                           `json:"path"`
	Source     string                           `json:"source"`
	Validation string                           `json:"validation"`
	Parameters map[string]mediaCatalogParameter `json:"parameters"`
	Reference  model.MediaReference             `json:"reference"`
}

type mediaCatalogParameter struct {
	Type     string   `json:"type"`
	Examples []string `json:"examples,omitempty"`
	Minimum  *int     `json:"minimum,omitempty"`
	Maximum  *int     `json:"maximum,omitempty"`
}

type mediaDefaultEntry struct {
	Model      *string `json:"model"`
	ReasonCode string  `json:"reason_code"`
}

type mediaPolicyUpdateRequest struct {
	ExpectedVersion string          `json:"expected_version"`
	Policy          json.RawMessage `json:"policy"`
}

// Recommended input counts from Google's image generation guide. In
// particular, three is a quality recommendation for 2.5, not a relay limit.
var mediaGeminiReferenceCounts = map[string]int{
	"gemini-2.5-flash-image":         3,
	"gemini-3-pro-image":             14,
	"gemini-3-pro-image-preview":     14,
	"gemini-3.1-flash-image":         14,
	"gemini-3.1-flash-image-preview": 14,
}

var mediaGeminiAspectRatio = model.MediaParameter{
	Type: "string",
	Enum: []string{"1:1", "16:9", "9:16"},
}

var mediaGeminiResolution = model.MediaParameter{
	Type: "string",
	Enum: []string{"1K", "2K", "4K"},
}

var mediaGPTImageSize = model.MediaParameter{
	Type: "string",
	Enum: []string{"auto", "1024x1024", "1536x1024", "1024x1536", "1600x1600", "2048x2048", "2048x1152", "3840x2160", "2160x3840"},
}

func mediaOpenAIImageParameters(id string) map[string]model.MediaParameter {
	// Match dated snapshots without treating vendor suffixes as a model ID.
	if dash := len(id) - len(time.DateOnly) - 1; dash > 0 && id[dash] == '-' {
		if _, err := time.Parse(time.DateOnly, id[dash+1:]); err == nil {
			id = id[:dash]
		}
	}
	sizes := mediaGPTImageSize
	qualities := []string{"auto", "low", "medium", "high"}
	switch id {
	case "gpt-image-1", "gpt-image-1-mini", "gpt-image-1.5":
		sizes.Enum = []string{"auto", "1024x1024", "1536x1024", "1024x1536"}
	case "gpt-image-2":
	case "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst",
		"gpt-image-2.6", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst":
		qualities = append(qualities, "xhigh", "max")
	default:
		return map[string]model.MediaParameter{}
	}
	return map[string]model.MediaParameter{
		"size":    sizes,
		"quality": {Type: "string", Enum: qualities},
	}
}

func catalogOperation(op model.MediaOperation, imageAdapter int) *mediaCatalogOperation {
	result := mediaCatalogOperation{
		Protocol: op.Protocol, Path: op.Path, Reference: op.Reference,
		Validation: "upstream", Source: "protocol",
		Parameters: make(map[string]mediaCatalogParameter, len(op.Parameters)),
	}
	for name, rule := range op.Parameters {
		result.Parameters[name] = mediaCatalogParameter{
			Type: rule.Type, Examples: rule.Enum, Minimum: rule.Minimum, Maximum: rule.Maximum,
		}
	}
	if op.Protocol == "gemini_generate_content" {
		result.Source = "model"
	}
	if op.Protocol == "openai_images" {
		if len(op.Parameters["quality"].Enum) > 0 {
			result.Source = "model"
		}
		for _, name := range []string{"size", "quality", "background", "moderation", "complexity", "style", "output_format"} {
			if _, present := result.Parameters[name]; !present {
				result.Parameters[name] = mediaCatalogParameter{Type: "string"}
			}
		}
		if op.Reference.Input != "none" {
			result.Parameters["input_fidelity"] = mediaCatalogParameter{Type: "string"}
		}
		if _, present := result.Parameters["n"]; !present {
			minN, maxN := 1, 10
			result.Parameters["n"] = mediaCatalogParameter{Type: "integer", Minimum: &minN, Maximum: &maxN}
		}
		// These adapters translate only a subset of the Images request. Never
		// advertise fields that would be silently lost on a possible route.
		if imageAdapter != 0 {
			result.Source = "adapter"
			for name := range result.Parameters {
				if name == "n" || name == "response_format" ||
					(imageAdapter == constant.ChannelTypeGemini && (name == "size" || name == "quality")) {
					continue
				}
				delete(result.Parameters, name)
			}
		}
	}
	return &result
}

func mediaNoReference() model.MediaReference {
	return model.MediaReference{Input: "none", MaxImages: 0}
}

func mediaGeminiParameters(id string) map[string]model.MediaParameter {
	parameters := map[string]model.MediaParameter{
		"aspect_ratio": mediaGeminiAspectRatio,
	}
	if id != "gemini-2.5-flash-image" {
		parameters["resolution"] = mediaGeminiResolution
	}
	return parameters
}

func mediaVideoParameters() map[string]model.MediaParameter {
	secondsMin, secondsMax := 1, 15
	return map[string]model.MediaParameter{
		"seconds":      {Type: "integer", Minimum: &secondsMin, Maximum: &secondsMax},
		"size":         {Type: "string", Enum: []string{"720x1280", "1280x720", "1024x1792", "1792x1024"}},
		"aspect_ratio": {Type: "string", Enum: []string{"1:1", "16:9", "9:16", "4:3", "3:4", "3:2", "2:3"}},
		"resolution":   {Type: "string", Enum: []string{"480p", "720p"}},
	}
}

func openDesignKlingBinding(id string, bindings []jsplugin.ProtocolBinding) *jsplugin.LoadedPlugin {
	if id != constant.OpenDesignKlingModel || len(bindings) != 1 || bindings[0].Plugin == nil || bindings[0].Plugin.Meta.Key != constant.OpenDesignVideoPlugin {
		return nil
	}
	return bindings[0].Plugin
}

func openDesignKlingProfile(version string) model.MediaModelProfile {
	minSeconds, maxSeconds := 3, 45
	operation := func(ratios []string, reference model.MediaReference) model.MediaOperation {
		return model.MediaOperation{
			Protocol: "openai_video", Path: "/v1/videos", Reference: reference,
			Parameters: map[string]model.MediaParameter{
				"seconds":      {Type: "integer", Minimum: &minSeconds, Maximum: &maxSeconds},
				"resolution":   {Type: "string", Enum: []string{"480p", "1080p"}},
				"aspect_ratio": {Type: "string", Enum: ratios},
			},
		}
	}
	text := operation([]string{"16:9", "9:16", "1:1", "21:9", "4:3", "3:4"}, mediaNoReference())
	text.Parameters["size"] = model.MediaParameter{Type: "string", Enum: []string{"854x480", "480x854", "1920x1080", "1080x1920"}}
	ops := map[string]model.MediaOperation{"text_to_video": text}
	switch version {
	case "1.0.0":
		// Text only.
	case "1.1.0":
		ops["image_to_video"] = operation([]string{"adaptive"}, model.MediaReference{Input: "inline", MaxImages: 1})
	default:
		imageOp := operation(append([]string{"adaptive"}, text.Parameters["aspect_ratio"].Enum...), model.MediaReference{Input: "inline", MaxImages: 9})
		imageOp.Parameters["reference_mode"] = model.MediaParameter{Type: "string", Enum: []string{"first_frame", "first_last", "reference"}}
		ops["image_to_video"] = imageOp
	}
	return model.MediaModelProfile{ID: constant.OpenDesignKlingModel, Type: "video", Operations: ops}
}

func mediaPresetProfile(id string, endpoints map[string]bool, generation *jsplugin.RoutingGeneration) (model.MediaModelProfile, bool) {
	if refs, known := mediaGeminiReferenceCounts[id]; known && endpoints[string(constant.EndpointTypeGemini)] {
		parameters := mediaGeminiParameters(id)
		return model.MediaModelProfile{
			ID:   id,
			Type: "image",
			Operations: map[string]model.MediaOperation{
				"text_to_image": {
					Protocol:   "gemini_generate_content",
					Path:       "/v1beta/models/{model}:generateContent",
					Parameters: parameters,
					Reference:  mediaNoReference(),
				},
				"image_to_image": {
					Protocol:   "gemini_generate_content",
					Path:       "/v1beta/models/{model}:generateContent",
					Parameters: parameters,
					Reference:  model.MediaReference{Input: "inline", MaxImages: refs},
				},
			},
		}, true
	}
	hasImage := endpoints[string(constant.EndpointTypeImageGeneration)]
	hasVideo := endpoints[string(constant.EndpointTypeOpenAIVideo)]
	if hasVideo && (!hasImage || len(mediaVideoBindingList(generation, id)) > 0) {
		if id == constant.OpenDesignKlingModel {
			if plugin := openDesignKlingBinding(id, mediaVideoBindingList(generation, id)); plugin != nil {
				return openDesignKlingProfile(plugin.Meta.Version), true
			}
		}
		return model.MediaModelProfile{
			ID:   id,
			Type: "video",
			Operations: map[string]model.MediaOperation{
				"text_to_video": {
					Protocol:   "openai_video",
					Path:       "/v1/videos",
					Parameters: mediaVideoParameters(),
					Reference:  mediaNoReference(),
				},
				"image_to_video": {
					Protocol:   "openai_video",
					Path:       "/v1/videos",
					Parameters: mediaVideoParameters(),
					Reference:  model.MediaReference{Input: "url", MaxImages: 1},
				},
			},
		}, true
	}
	if hasImage {
		parameters := mediaOpenAIImageParameters(id)
		return model.MediaModelProfile{
			ID:   id,
			Type: "image",
			Operations: map[string]model.MediaOperation{
				"text_to_image": {
					Protocol:   "openai_images",
					Path:       "/v1/images/generations",
					Parameters: parameters,
					Reference:  mediaNoReference(),
				},
				"image_to_image": {
					Protocol:   "openai_images",
					Path:       "/v1/images/edits",
					Parameters: parameters,
					Reference:  model.MediaReference{Input: "inline", MaxImages: 16},
				},
			},
		}, true
	}
	return model.MediaModelProfile{}, false
}

func mediaVideoBindingList(generation *jsplugin.RoutingGeneration, modelName string) []jsplugin.ProtocolBinding {
	_, bindings := mediaVideoBindings(generation, "openai_video", modelName)
	return bindings
}

func resolveMediaPolicy(policy model.MediaPolicy) (model.MediaPolicy, error) {
	ordinary, _, err := model.SearchModelsWithChannels("", "", "", "", 0, -1)
	if err != nil {
		return model.MediaPolicy{}, err
	}
	connections, err := model.GetModelConnections()
	if err != nil {
		return model.MediaPolicy{}, err
	}
	endpointsByID := make(map[string]map[string]bool)
	for _, connection := range connections {
		set := endpointsByID[connection.Model]
		if set == nil {
			set = make(map[string]bool)
			endpointsByID[connection.Model] = set
		}
		for _, endpoint := range common.GetEndpointTypesByChannelType(connection.ChannelType, connection.Model) {
			set[string(endpoint)] = true
		}
	}
	stored := make(map[string]model.MediaModelProfile, len(policy.Models))
	for _, profile := range policy.Models {
		stored[profile.ID] = profile
	}
	generation := jsplugin.DefaultRegistry.Generation()
	resolved := policy
	resolved.Models = make([]model.MediaModelProfile, 0)
	seen := make(map[string]bool)
	for _, row := range ordinary {
		if row == nil || row.NameRule != model.NameRuleExact || seen[row.ModelName] {
			continue
		}
		seen[row.ModelName] = true
		endpoints := endpointsByID[row.ModelName]
		if endpoints == nil {
			endpoints = make(map[string]bool)
		}
		for _, endpoint := range model.GetModelSupportEndpointTypes(row.ModelName) {
			endpoints[string(endpoint)] = true
		}
		if strings.TrimSpace(row.Endpoints) != "" {
			var declared any
			if err := common.UnmarshalJsonStr(row.Endpoints, &declared); err == nil {
				switch value := declared.(type) {
				case []any:
					for _, item := range value {
						if name, ok := item.(string); ok && strings.TrimSpace(name) != "" {
							endpoints[name] = true
						}
					}
				case map[string]any:
					for name, detail := range value {
						switch detail.(type) {
						case string, map[string]any:
							endpoints[name] = true
						}
					}
				}
			}
		}
		if len(mediaVideoBindingList(generation, row.ModelName)) > 0 {
			endpoints[string(constant.EndpointTypeOpenAIVideo)] = true
		}
		profile, ok := mediaPresetProfile(row.ModelName, endpoints, generation)
		previous, existed := stored[row.ModelName]
		if !ok && existed {
			profile = previous
			ok = true
		}
		if !ok {
			continue
		}
		if existed {
			profile.SelectionHint = previous.SelectionHint
		}
		resolved.Models = append(resolved.Models, profile)
	}
	slices.SortFunc(resolved.Models, func(a, b model.MediaModelProfile) int {
		return strings.Compare(a.ID, b.ID)
	})
	return resolved, nil
}

func mediaCatalogUnavailable(c *gin.Context, err error) {
	common.SysError("media models: catalog resolution failed: " + err.Error())
	c.JSON(http.StatusInternalServerError, gin.H{
		"success": false,
		"code":    "media_catalog_unavailable",
		"message": "media model catalog is unavailable",
	})
}

func GetMediaModelsPolicy(c *gin.Context) {
	setNoStore(c)
	snapshot, err := model.GetMediaPolicy()
	if err != nil {
		common.SysError("media models: policy lookup failed: " + err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"code":    "media_policy_unavailable",
			"message": "media model policy is unavailable",
		})
		return
	}
	resolved, err := resolveMediaPolicy(snapshot.Policy)
	if err != nil {
		mediaCatalogUnavailable(c, err)
		return
	}
	snapshot.Policy = resolved
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    snapshot,
	})
}

func UpdateMediaModelsPolicy(c *gin.Context) {
	setNoStore(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, mediaPolicyMaxBodyBytes)
	var request mediaPolicyUpdateRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		mediaPolicyValidationError(c, "request body must be valid JSON within 1MiB")
		return
	}
	if strings.TrimSpace(request.ExpectedVersion) == "" {
		mediaPolicyValidationError(c, "expected_version is required")
		return
	}
	if len(request.Policy) == 0 {
		mediaPolicyValidationError(c, "policy is required")
		return
	}
	if err := model.ValidateMediaPolicyRaw(request.Policy); err != nil {
		mediaPolicyValidationError(c, err.Error())
		return
	}
	var policy model.MediaPolicy
	if err := common.Unmarshal(request.Policy, &policy); err != nil {
		mediaPolicyValidationError(c, "policy must match the media model policy schema")
		return
	}
	if err := model.ValidateMediaPolicy(policy); err != nil {
		mediaPolicyValidationError(c, err.Error())
		return
	}
	current, err := model.GetMediaPolicy()
	if err != nil {
		common.SysError("media models: policy lookup failed: " + err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"code":    "media_policy_unavailable",
			"message": "media model policy is unavailable",
		})
		return
	}
	resolved, err := resolveMediaPolicy(current.Policy)
	if err != nil {
		mediaCatalogUnavailable(c, err)
		return
	}
	incomingByID := make(map[string]model.MediaModelProfile, len(policy.Models))
	for _, incoming := range policy.Models {
		known := false
		for i := range resolved.Models {
			if resolved.Models[i].ID == incoming.ID {
				known = true
				resolved.Models[i].SelectionHint = incoming.SelectionHint
				break
			}
		}
		if !known {
			incomingByID[incoming.ID] = incoming
		}
	}
	for id := range incomingByID {
		mediaPolicyValidationError(c, fmt.Sprintf("model %q is not an available media model", id))
		return
	}
	resolved.ImagePriority = policy.ImagePriority
	resolved.VideoPriority = policy.VideoPriority
	if err := model.ValidateMediaPolicy(resolved); err != nil {
		mediaPolicyValidationError(c, err.Error())
		return
	}
	snapshot, err := model.UpdateMediaPolicy(request.ExpectedVersion, resolved)
	if errors.Is(err, model.ErrMediaPolicyConflict) {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"code":    "media_policy_conflict",
			"message": "media model policy changed; reload before saving",
		})
		return
	}
	if err != nil {
		common.SysError("media models: policy save failed: " + err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"code":    "media_policy_unavailable",
			"message": "media model policy could not be saved",
		})
		return
	}
	modelIDs := make([]string, 0, len(snapshot.Policy.Models))
	for _, profile := range snapshot.Policy.Models {
		modelIDs = append(modelIDs, profile.ID)
	}
	recordManageAudit(c, "model.media_policy.update", map[string]any{
		"config_version": snapshot.ConfigVersion,
		"model_ids":      modelIDs,
		"model_count":    len(modelIDs),
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    snapshot,
	})
}

func mediaPolicyValidationError(c *gin.Context, message string) {
	c.JSON(http.StatusBadRequest, gin.H{
		"success": false,
		"code":    "invalid_media_policy",
		"message": message,
	})
}

func setNoStore(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
}

func MediaModels(c *gin.Context) {
	setNoStore(c)
	mediaType, operation, ok := parseMediaModelsQuery(c)
	if !ok {
		return
	}
	snapshot, err := model.GetMediaPolicy()
	if err != nil {
		common.SysError("media models: policy lookup failed: " + err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"code":    "media_policy_unavailable",
			"message": "media model policy is unavailable",
		})
		return
	}
	resolved, err := resolveMediaPolicy(snapshot.Policy)
	if err != nil {
		mediaCatalogUnavailable(c, err)
		return
	}
	snapshot.Policy = resolved
	acceptUnset, err := mediaAcceptUnsetModels(c)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"code":    "settings_lookup_failed",
			"message": "user settings lookup failed",
		})
		return
	}
	groups, err := getModelListGroups(c)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"code":    "group_lookup_failed",
			"message": "get user group failed",
		})
		return
	}
	tokenLimited := common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled)
	tokenModelLimit := map[string]bool{}
	if tokenLimited {
		if value, exists := common.GetContextKey(c, constant.ContextKeyTokenModelLimit); exists {
			tokenModelLimit, _ = value.(map[string]bool)
		}
	}
	generation := jsplugin.DefaultRegistry.Generation()
	constraints := service.GetChannelConstraints(c)
	items := make([]mediaCatalogItem, 0, len(snapshot.Policy.Models))
	for _, profile := range snapshot.Policy.Models {
		if mediaType != "" && profile.Type != mediaType {
			continue
		}
		if tokenLimited {
			matching := ratio_setting.RoutingMatchModelName(profile.ID)
			if !tokenModelLimit[profile.ID] && !tokenModelLimit[matching] {
				continue
			}
		}
		operations := make(map[string]mediaCatalogOperation, len(profile.Operations))
		var opErr error
		for operationName, op := range profile.Operations {
			if operation != "" && operationName != operation {
				continue
			}
			available, err := availableMediaOperation(generation, constraints, groups.ownerGroups, profile, operationName, op, acceptUnset)
			if err != nil {
				opErr = err
				break
			}
			if available != nil {
				operations[operationName] = *available
			}
		}
		if opErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"code":    "channel_lookup_failed",
				"message": "channel lookup failed",
			})
			return
		}
		if len(operations) == 0 {
			continue
		}
		items = append(items, mediaCatalogItem{
			ID:            profile.ID,
			Type:          profile.Type,
			Operations:    operations,
			SelectionHint: profile.SelectionHint,
			Availability: mediaAvailabilityWire{
				Routable: true,
				Health:   "unknown",
			},
		})
	}
	orderMediaCatalogItems(items, snapshot.Policy)
	defaults := mediaCatalogDefaults(items, snapshot.Policy, mediaType, operation)
	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"version":        1,
		"object":         "media_model_catalog",
		"generated_at":   time.Now().UTC().Format(time.RFC3339),
		"config_version": snapshot.ConfigVersion,
		"data":           items,
		"defaults":       defaults,
	})
}

func parseMediaModelsQuery(c *gin.Context) (mediaType string, operation string, ok bool) {
	types := c.Request.URL.Query()["type"]
	operations := c.Request.URL.Query()["operation"]
	if len(types) > 1 || len(operations) > 1 {
		mediaModelsQueryError(c, "type and operation accept a single value")
		return "", "", false
	}
	if len(types) == 1 {
		mediaType = types[0]
		if mediaType != "image" && mediaType != "video" {
			mediaModelsQueryError(c, "type must be image or video")
			return "", "", false
		}
	}
	if len(operations) == 1 {
		operation = operations[0]
		inferred, known := mediaOperationMediaType[operation]
		if !known {
			mediaModelsQueryError(c, "operation must be one of text_to_image, image_to_image, text_to_video, image_to_video")
			return "", "", false
		}
		if mediaType != "" && mediaType != inferred {
			mediaModelsQueryError(c, "operation does not match type")
			return "", "", false
		}
		mediaType = inferred
	}
	return mediaType, operation, true
}

func mediaModelsQueryError(c *gin.Context, message string) {
	c.JSON(http.StatusBadRequest, gin.H{
		"success": false,
		"code":    "invalid_media_models_query",
		"message": message,
	})
}

func mediaAcceptUnsetModels(c *gin.Context) (bool, error) {
	if operation_setting.SelfUseModeEnabled {
		return true, nil
	}
	userID := c.GetInt("id")
	if userID <= 0 {
		return false, nil
	}
	userSettings, err := model.GetUserSetting(userID, false)
	if err != nil {
		return false, err
	}
	return userSettings.AcceptUnsetRatioModel, nil
}

func availableMediaOperation(generation *jsplugin.RoutingGeneration, constraints *hostdto.ChannelConstraints, groups []string, profile model.MediaModelProfile, operationName string, op model.MediaOperation, acceptUnset bool) (*mediaCatalogOperation, error) {
	if op.Protocol == "openai_video" && !jsplugin.DefaultRegistry.Enabled() {
		return nil, nil
	}
	candidates, err := model.GetMediaModelChannels(groups, profile.ID, constraints)
	if err != nil {
		return nil, err
	}
	opPath := op.Path
	if strings.Contains(opPath, "{model}") {
		opPath = strings.ReplaceAll(opPath, "{model}", url.PathEscape(profile.ID))
	}
	filters := make([]hostdto.ChannelFilter, 0, len(constraints.Filters)+1)
	filters = append(filters, constraints.Filters...)
	filters = append(filters, hostdto.ChannelFilter{Kind: hostdto.FilterRequestPath, RequestPath: opPath})
	mappedModel, bindings := mediaVideoBindings(generation, op.Protocol, profile.ID)
	if len(bindings) > 0 {
		identity := hostdto.ChannelFilter{Kind: hostdto.FilterTaskPluginIdentity}
		for _, binding := range bindings {
			if binding.Plugin == nil {
				continue
			}
			if identity.TaskPluginKey == "" {
				identity.TaskPluginKey = binding.Plugin.Meta.Key
			}
			identity.TaskPluginKeys = append(identity.TaskPluginKeys, binding.Plugin.Meta.Key)
			identity.TaskPluginChannelTypes = append(identity.TaskPluginChannelTypes, binding.Plugin.Meta.ChannelTypes...)
		}
		filters = append(filters, identity)
	}
	var imageTarget string
	var imageAdapter int
	eligible := 0
	for _, channel := range candidates {
		if satisfied, _ := model.ChannelSatisfiesFilters(channel, profile.ID, filters); !satisfied {
			continue
		}
		boundPlugin, supported := mediaChannelSupportsOperation(generation, bindings, channel, profile, operationName, op)
		if !supported || !mediaChannelBillingOK(boundPlugin, profile.ID, mappedModel, acceptUnset) {
			return nil, nil
		}
		if op.Protocol == "openai_images" {
			target := model.MappedUpstreamModel(channel, profile.ID)
			if eligible == 0 {
				imageTarget = target
			} else if imageTarget != target {
				imageTarget = ""
			}
			if channel.Type == constant.ChannelTypeXai || (channel.Type == constant.ChannelTypeGemini && imageAdapter == 0) {
				imageAdapter = channel.Type
			}
		}
		eligible++
	}
	if eligible == 0 {
		return nil, nil
	}
	// Aliases can map to different providers for different tokens. Only use
	// model-specific examples when the eligible routes agree on the target.
	if op.Protocol == "openai_images" && profile.ID != imageTarget {
		op.Parameters = mediaOpenAIImageParameters(imageTarget)
	}
	result := catalogOperation(op, imageAdapter)
	if openDesignKlingBinding(profile.ID, bindings) != nil {
		result.Source = "adapter"
	}
	return result, nil
}

func mediaVideoBindings(generation *jsplugin.RoutingGeneration, protocol string, modelName string) (string, []jsplugin.ProtocolBinding) {
	if protocol != "openai_video" || generation == nil {
		return modelName, nil
	}
	lookup := modelName
	if canonical, ok := generation.CanonicalModel(modelName); ok && canonical != "" {
		lookup = canonical
	}
	bindings := generation.LookupEndpointCandidates(http.MethodPost, "/v1/videos", lookup)
	if len(bindings) == 0 {
		if target, resolved := model.ResolveTaskModelAlias(generation, modelName); resolved && target.Declared != "" {
			if aliasBindings := generation.LookupEndpointCandidates(http.MethodPost, "/v1/videos", target.Declared); len(aliasBindings) > 0 {
				return target.Declared, aliasBindings
			}
		}
	}
	return lookup, bindings
}

func mediaChannelSupportsOperation(generation *jsplugin.RoutingGeneration, bindings []jsplugin.ProtocolBinding, channel *model.Channel, profile model.MediaModelProfile, operationName string, op model.MediaOperation) (*jsplugin.LoadedPlugin, bool) {
	switch op.Protocol {
	case "openai_images":
		switch channel.Type {
		case constant.ChannelTypeOpenAI, constant.ChannelTypeAzure, constant.ChannelTypeNewAPI:
			return nil, true
		case constant.ChannelTypeAdvancedCustom:
			return nil, true
		case constant.ChannelTypeGemini:
			if operationName != "text_to_image" {
				return nil, false
			}
			mapped := model.MappedUpstreamModel(channel, profile.ID)
			return nil, strings.HasPrefix(mapped, "imagen")
		case constant.ChannelTypeXai:
			return nil, operationName == "text_to_image"
		default:
			return nil, false
		}
	case "gemini_generate_content":
		switch channel.Type {
		case constant.ChannelTypeGemini, constant.ChannelTypeNewAPI, constant.ChannelTypeAdvancedCustom:
			return nil, true
		default:
			return nil, false
		}
	case "openai_video":
		return mediaVideoChannelSupport(generation, bindings, channel)
	default:
		return nil, false
	}
}

func mediaVideoChannelSupport(generation *jsplugin.RoutingGeneration, bindings []jsplugin.ProtocolBinding, channel *model.Channel) (*jsplugin.LoadedPlugin, bool) {
	if channel.Type == constant.ChannelTypeTaskPlugin {
		key := channel.GetSetting().TaskPluginKey
		for _, binding := range bindings {
			if binding.Plugin != nil && binding.Plugin.Meta.Key == key {
				return binding.Plugin, true
			}
		}
		return nil, false
	}
	for _, binding := range bindings {
		if binding.Plugin != nil && slices.Contains(binding.Plugin.Meta.ChannelTypes, channel.Type) {
			return binding.Plugin, true
		}
	}
	if len(bindings) == 0 && generation != nil && (channel.Type == constant.ChannelTypeOpenAI || channel.Type == constant.ChannelTypeSora) {
		for _, plugin := range generation.PluginsByChannelType(channel.Type) {
			if pluginDeclaresOpenAIVideo(plugin) {
				return plugin, true
			}
		}
	}
	return nil, false
}

func pluginDeclaresOpenAIVideo(plugin *jsplugin.LoadedPlugin) bool {
	for _, claim := range plugin.Meta.Protocols {
		if claim.Name == "openai_video" {
			return true
		}
	}
	return false
}

func mediaChannelBillingOK(plugin *jsplugin.LoadedPlugin, modelName string, mappedModel string, acceptUnset bool) bool {
	if plugin != nil {
		expr, _, exists := billing_setting.ResolveTaskBillingExpr(plugin.Meta.Key, modelName, mappedModel)
		if exists || billing_setting.GetBillingMode(modelName) == billing_setting.BillingModeTieredExpr {
			schemaModel := mappedModel
			if schemaModel == "" {
				schemaModel = modelName
			}
			schema, _ := plugin.Meta.UsageForModel(schemaModel)
			return billing_setting.TaskExprCompatible(expr, schema)
		}
	}
	if acceptUnset {
		return true
	}
	return helper.HasModelBillingConfig(modelName)
}

func orderMediaCatalogItems(items []mediaCatalogItem, policy model.MediaPolicy) {
	rank := make(map[string]int)
	for i, id := range policy.ImagePriority {
		rank["image:"+id] = i
	}
	for i, id := range policy.VideoPriority {
		rank["video:"+id] = i
	}
	slices.SortStableFunc(items, func(a, b mediaCatalogItem) int {
		rankA, okA := rank[a.Type+":"+a.ID]
		rankB, okB := rank[b.Type+":"+b.ID]
		switch {
		case okA && !okB:
			return -1
		case !okA && okB:
			return 1
		case okA && okB && rankA != rankB:
			return rankA - rankB
		}
		if a.Type != b.Type {
			return strings.Compare(a.Type, b.Type)
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func mediaCatalogDefaults(items []mediaCatalogItem, policy model.MediaPolicy, mediaType string, operation string) map[string]mediaDefaultEntry {
	result := make(map[string]mediaDefaultEntry, 2)
	for _, kind := range []string{"image", "video"} {
		if mediaType != "" && mediaType != kind {
			result[kind] = mediaDefaultEntry{ReasonCode: "not_requested"}
			continue
		}
		wanted := operation
		if wanted == "" {
			wanted = mediaDefaultOperation[kind]
		}
		priorities := policy.ImagePriority
		if kind == "video" {
			priorities = policy.VideoPriority
		}
		hasCandidates := false
		var chosen *string
		for _, id := range priorities {
			for i := range items {
				if items[i].Type != kind || items[i].ID != id {
					continue
				}
				hasCandidates = true
				if _, exists := items[i].Operations[wanted]; exists && chosen == nil {
					modelID := items[i].ID
					chosen = &modelID
				}
			}
			if chosen != nil {
				break
			}
		}
		if !hasCandidates {
			for i := range items {
				if items[i].Type == kind {
					hasCandidates = true
					break
				}
			}
		}
		switch {
		case chosen != nil:
			result[kind] = mediaDefaultEntry{Model: chosen, ReasonCode: "ok"}
		case !hasCandidates:
			result[kind] = mediaDefaultEntry{ReasonCode: "no_available_model"}
		default:
			result[kind] = mediaDefaultEntry{ReasonCode: "no_recommended_model"}
		}
	}
	return result
}
