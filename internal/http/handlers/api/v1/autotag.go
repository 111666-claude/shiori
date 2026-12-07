package api_v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-shiori/shiori/internal/http/middleware"
	"github.com/go-shiori/shiori/internal/http/response"
	"github.com/go-shiori/shiori/internal/model"
)

// @Summary					List auto tag rules
// @Description				List all administrator-configured automatic tag rules
// @Tags						AutoTagRules
// @securityDefinitions.apikey	ApiKeyAuth
// @Produce					json
// @Success					200	{array}		model.AutoTagRuleDTO
// @Failure					403	{object}	nil	"Authentication required"
// @Failure					500	{object}	nil	"Internal server error"
// @Router						/api/v1/auto-tag-rules [get]
func HandleListAutoTagRules(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	rules, err := deps.Domains().AutoTagRules().ListRules(c.Request().Context())
	if err != nil {
		deps.Logger().WithError(err).Error("failed to list auto tag rules")
		response.SendInternalServerError(c)
		return
	}

	response.SendJSON(c, http.StatusOK, rules)
}

// @Summary					Get auto tag rule
// @Description				Get an automatic tag rule by ID
// @Tags						AutoTagRules
// @securityDefinitions.apikey	ApiKeyAuth
// @Produce					json
// @Param						id	path		int	true	"Rule ID"
// @Success					200	{object}	model.AutoTagRuleDTO
// @Failure					403	{object}	nil	"Authentication required"
// @Failure					404	{object}	nil	"Rule not found"
// @Failure					500	{object}	nil	"Internal server error"
// @Router						/api/v1/auto-tag-rules/{id} [get]
func HandleGetAutoTagRule(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid rule ID")
		return
	}

	rule, err := deps.Domains().AutoTagRules().GetRule(c.Request().Context(), id)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			response.NotFound(c)
			return
		}
		deps.Logger().WithError(err).Error("failed to get auto tag rule")
		response.SendInternalServerError(c)
		return
	}

	response.SendJSON(c, http.StatusOK, rule)
}

// autoTagRulePayload is the request body for creating or updating a rule.
type autoTagRulePayload struct {
	Domain     string `json:"domain"`
	PathPrefix string `json:"path_prefix"`
	TagID      int    `json:"tag_id"`
}

func decodeAutoTagRulePayload(deps model.Dependencies, c model.WebContext) (model.AutoTagRuleDTO, bool) {
	var payload autoTagRulePayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request body")
		return model.AutoTagRuleDTO{}, false
	}
	if payload.Domain == "" {
		response.SendError(c, http.StatusBadRequest, "Domain is required")
		return model.AutoTagRuleDTO{}, false
	}
	if payload.TagID == 0 {
		response.SendError(c, http.StatusBadRequest, "Tag ID is required")
		return model.AutoTagRuleDTO{}, false
	}

	return model.AutoTagRuleDTO{
		AutoTagRule: model.AutoTagRule{
			Domain:     payload.Domain,
			PathPrefix: payload.PathPrefix,
			TagID:      payload.TagID,
		},
	}, true
}

func sendAutoTagRuleDomainError(deps model.Dependencies, c model.WebContext, err error) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		response.NotFound(c)
	case errors.Is(err, model.ErrTagNotFound):
		response.SendError(c, http.StatusBadRequest, "Tag not found")
	default:
		deps.Logger().WithError(err).Error("auto tag rule operation failed")
		response.SendInternalServerError(c)
	}
}

// @Summary					Create auto tag rule
// @Description				Create a new automatic tag rule (admin only)
// @Tags						AutoTagRules
// @securityDefinitions.apikey	ApiKeyAuth
// @Accept						json
// @Produce					json
// @Param						rule	body		api_v1.autoTagRulePayload	true	"Rule data"
// @Success					201		{object}	model.AutoTagRuleDTO
// @Failure					400		{object}	nil	"Invalid request"
// @Failure					403		{object}	nil	"Admin access required"
// @Failure					500		{object}	nil	"Internal server error"
// @Router						/api/v1/auto-tag-rules [post]
func HandleCreateAutoTagRule(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInAdmin(deps, c); err != nil {
		return
	}

	rule, ok := decodeAutoTagRulePayload(deps, c)
	if !ok {
		return
	}

	created, err := deps.Domains().AutoTagRules().CreateRule(c.Request().Context(), rule)
	if err != nil {
		sendAutoTagRuleDomainError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusCreated, created)
}

// @Summary					Update auto tag rule
// @Description				Update an automatic tag rule, bumping its version (admin only)
// @Tags						AutoTagRules
// @securityDefinitions.apikey	ApiKeyAuth
// @Accept						json
// @Produce					json
// @Param						id		path		int							true	"Rule ID"
// @Param						rule	body		api_v1.autoTagRulePayload	true	"Rule data"
// @Success					200		{object}	model.AutoTagRuleDTO
// @Failure					400		{object}	nil	"Invalid request"
// @Failure					403		{object}	nil	"Admin access required"
// @Failure					404		{object}	nil	"Rule not found"
// @Failure					500		{object}	nil	"Internal server error"
// @Router						/api/v1/auto-tag-rules/{id} [put]
func HandleUpdateAutoTagRule(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInAdmin(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid rule ID")
		return
	}

	rule, ok := decodeAutoTagRulePayload(deps, c)
	if !ok {
		return
	}
	rule.ID = id

	updated, err := deps.Domains().AutoTagRules().UpdateRule(c.Request().Context(), rule)
	if err != nil {
		sendAutoTagRuleDomainError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, updated)
}

// @Summary					Delete auto tag rule
// @Description				Delete an automatic tag rule (admin only)
// @Tags						AutoTagRules
// @securityDefinitions.apikey	ApiKeyAuth
// @Param						id	path	int	true	"Rule ID"
// @Success					204	{object}	nil
// @Failure					403	{object}	nil	"Admin access required"
// @Failure					404	{object}	nil	"Rule not found"
// @Failure					500	{object}	nil	"Internal server error"
// @Router						/api/v1/auto-tag-rules/{id} [delete]
func HandleDeleteAutoTagRule(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInAdmin(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid rule ID")
		return
	}

	if err := deps.Domains().AutoTagRules().DeleteRule(c.Request().Context(), id); err != nil {
		sendAutoTagRuleDomainError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusNoContent, nil)
}

// @Summary					Preview auto tag rule
// @Description				Preview which bookmarks an automatic tag rule currently affects, without changing anything (admin only)
// @Tags						AutoTagRules
// @securityDefinitions.apikey	ApiKeyAuth
// @Produce					json
// @Param						id	path		int	true	"Rule ID"
// @Success					200	{object}	model.AutoTagRulePreview
// @Failure					403	{object}	nil	"Admin access required"
// @Failure					404	{object}	nil	"Rule not found"
// @Failure					500	{object}	nil	"Internal server error"
// @Router						/api/v1/auto-tag-rules/{id}/preview [post]
func HandlePreviewAutoTagRule(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInAdmin(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid rule ID")
		return
	}

	preview, err := deps.Domains().AutoTagRules().PreviewRule(c.Request().Context(), id)
	if err != nil {
		sendAutoTagRuleDomainError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, preview)
}

// autoTagRuleApplyPayload is the request body for applying a rule. Version
// must be the version returned by the preview the administrator is acting on.
type autoTagRuleApplyPayload struct {
	Version int `json:"version"`
}

// @Summary					Apply auto tag rule
// @Description				Recalculate an automatic tag rule over all bookmarks in batches, guarded by the rule version (admin only)
// @Tags						AutoTagRules
// @securityDefinitions.apikey	ApiKeyAuth
// @Accept						json
// @Produce					json
// @Param						id		path		int								true	"Rule ID"
// @Param						payload	body		api_v1.autoTagRuleApplyPayload	true	"Expected rule version"
// @Success					200		{object}	model.AutoTagRuleApplyResult
// @Failure					403		{object}	nil	"Admin access required"
// @Failure					404		{object}	nil	"Rule not found"
// @Failure					409		{object}	nil	"Rule was modified, preview again"
// @Failure					500		{object}	nil	"Internal server error"
// @Router						/api/v1/auto-tag-rules/{id}/apply [post]
func HandleApplyAutoTagRule(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInAdmin(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid rule ID")
		return
	}

	var payload autoTagRuleApplyPayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request body")
		return
	}

	result, err := deps.Domains().AutoTagRules().ApplyRule(c.Request().Context(), id, payload.Version)
	if err != nil {
		if errors.Is(err, model.ErrAutoTagRuleVersionConflict) {
			response.SendError(c, http.StatusConflict, err.Error())
			return
		}
		sendAutoTagRuleDomainError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, result)
}
