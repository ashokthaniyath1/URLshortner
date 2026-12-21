package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/middleware"
	"github.com/ashok/make-the-link-little/backend/internal/service"
)

// TenancyHandler exposes HTTP endpoints for workspaces, custom domains, and workspace tags.
type TenancyHandler struct {
	svc *service.TenancyService
}

// NewTenancyHandler constructs a TenancyHandler.
func NewTenancyHandler(svc *service.TenancyService) *TenancyHandler {
	return &TenancyHandler{svc: svc}
}

// ListWorkspaces handles GET /api/v1/workspaces.
func (h *TenancyHandler) ListWorkspaces(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	items, err := h.svc.ListWorkspaces(c.Request.Context(), principal.UserID, principal.Email)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// CreateWorkspace handles POST /api/v1/workspaces.
func (h *TenancyHandler) CreateWorkspace(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	var input domain.CreateWorkspaceInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	ws, err := h.svc.CreateWorkspace(c.Request.Context(), principal.UserID, input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, ws)
}

// ListCustomDomains handles GET /api/v1/workspaces/:wsId/domains.
func (h *TenancyHandler) ListCustomDomains(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	items, err := h.svc.ListCustomDomains(c.Request.Context(), principal.UserID, c.Param("wsId"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// AddCustomDomain handles POST /api/v1/workspaces/:wsId/domains.
func (h *TenancyHandler) AddCustomDomain(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	var input domain.CreateCustomDomainInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	dom, err := h.svc.AddCustomDomain(c.Request.Context(), principal.UserID, c.Param("wsId"), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dom)
}

// VerifyCustomDomain handles POST /api/v1/workspaces/:wsId/domains/:domainId/verify.
func (h *TenancyHandler) VerifyCustomDomain(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	dom, err := h.svc.VerifyCustomDomain(c.Request.Context(), principal.UserID, c.Param("wsId"), c.Param("domainId"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, dom)
}

// DeleteCustomDomain handles DELETE /api/v1/workspaces/:wsId/domains/:domainId.
func (h *TenancyHandler) DeleteCustomDomain(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	if err := h.svc.DeleteCustomDomain(c.Request.Context(), principal.UserID, c.Param("wsId"), c.Param("domainId")); err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ListTags handles GET /api/v1/workspaces/:wsId/tags.
func (h *TenancyHandler) ListTags(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	items, err := h.svc.ListTags(c.Request.Context(), principal.UserID, c.Param("wsId"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// CreateTag handles POST /api/v1/workspaces/:wsId/tags.
func (h *TenancyHandler) CreateTag(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	var input domain.CreateTagInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	tag, err := h.svc.CreateTag(c.Request.Context(), principal.UserID, c.Param("wsId"), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, tag)
}

// DeleteTag handles DELETE /api/v1/workspaces/:wsId/tags/:tagId.
func (h *TenancyHandler) DeleteTag(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	if err := h.svc.DeleteTag(c.Request.Context(), principal.UserID, c.Param("wsId"), c.Param("tagId")); err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
