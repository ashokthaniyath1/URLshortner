package handler

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/middleware"
	"github.com/ashok/make-the-link-little/backend/internal/service"
)

var publicPageTmpl = template.Must(template.New("public_page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>{{.Title}} — relay.</title>
<style>
  body { margin:0; font-family: -apple-system, BlinkMacSystemFont, "Inter", sans-serif;
         background:{{if eq .Theme "dark"}}#111111{{else if eq .Theme "paper"}}#F5F3EE{{else}}#FAFAFA{{end}};
         color:{{if eq .Theme "dark"}}#FAFAFA{{else}}#111111{{end}}; }
  .wrap { max-width:520px; margin:0 auto; padding:56px 20px 72px; }
  h1 { font-size:28px; letter-spacing:-0.03em; margin:0 0 8px; }
  .bio { font-size:14px; color:{{if eq .Theme "dark"}}#A3A3A3{{else}}#666666{{end}}; margin:0 0 32px; line-height:1.5; }
  .blk-link { display:block; padding:14px 18px; margin-bottom:12px; text-decoration:none; font-size:14px; font-weight:600;
              border:1px solid {{if eq .Theme "dark"}}#333333{{else}}#111111{{end}};
              background:{{if eq .Theme "dark"}}#1A1A1A{{else}}#FFFFFF{{end}};
              color:{{if eq .Theme "dark"}}#FAFAFA{{else}}#111111{{end}}; }
  .blk-link:hover { background:{{if eq .Theme "dark"}}#FAFAFA{{else}}#111111{{end}}; color:{{if eq .Theme "dark"}}#111111{{else}}#FAFAFA{{end}}; }
  .blk-heading { font-size:12px; font-family:monospace; text-transform:uppercase; letter-spacing:0.08em; margin:24px 0 10px; opacity:0.65; }
  .blk-text { font-size:14px; line-height:1.6; margin:0 0 14px; opacity:0.85; }
  .blk-divider { border:0; border-top:1px solid {{if eq .Theme "dark"}}#2E2E2E{{else}}#E5E5E5{{end}}; margin:24px 0; }
  footer { margin-top:48px; font-size:12px; font-family:monospace; opacity:0.55; }
</style>
</head>
<body>
  <main class="wrap">
    <h1>{{.Title}}</h1>
    {{if .Bio}}<p class="bio">{{.Bio}}</p>{{end}}
    {{range .Blocks}}
      {{if .IsVisible}}
        {{if eq .BlockType "link"}}
          {{if .URL}}<a class="blk-link" href="{{.URL}}" rel="noopener noreferrer">{{if .Label}}{{.Label}}{{else}}{{.URL}}{{end}}</a>{{end}}
        {{else if eq .BlockType "heading"}}
          <div class="blk-heading">{{.Label}}</div>
        {{else if eq .BlockType "text"}}
          <p class="blk-text">{{.Body}}</p>
        {{else if eq .BlockType "divider"}}
          <hr class="blk-divider" />
        {{end}}
      {{end}}
    {{end}}
    <footer>powered by relay.</footer>
  </main>
</body>
</html>`))

// PagesCampaignsHandler exposes HTTP endpoints for Link-in-Bio pages and UTM campaigns.
type PagesCampaignsHandler struct {
	svc *service.PagesCampaignsService
}

// NewPagesCampaignsHandler constructs a PagesCampaignsHandler.
func NewPagesCampaignsHandler(svc *service.PagesCampaignsService) *PagesCampaignsHandler {
	return &PagesCampaignsHandler{svc: svc}
}

func (h *PagesCampaignsHandler) ListPages(c *gin.Context) {
	p := middleware.GetPrincipal(c)
	items, err := h.svc.ListPages(c.Request.Context(), p.UserID, c.Param("wsId"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *PagesCampaignsHandler) CreatePage(c *gin.Context) {
	p := middleware.GetPrincipal(c)
	var input domain.CreatePageInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	page, err := h.svc.CreatePage(c.Request.Context(), p.UserID, c.Param("wsId"), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, page)
}

func (h *PagesCampaignsHandler) UpdatePage(c *gin.Context) {
	p := middleware.GetPrincipal(c)
	var input domain.UpdatePageInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	page, err := h.svc.UpdatePage(c.Request.Context(), p.UserID, c.Param("wsId"), c.Param("pageId"), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

func (h *PagesCampaignsHandler) DeletePage(c *gin.Context) {
	p := middleware.GetPrincipal(c)
	if err := h.svc.DeletePage(c.Request.Context(), p.UserID, c.Param("wsId"), c.Param("pageId")); err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// RenderPublicPage handles GET /p/:slug, serving XSS-safe HTML (or JSON if requested).
func (h *PagesCampaignsHandler) RenderPublicPage(c *gin.Context) {
	page, err := h.svc.ViewPublicPage(c.Request.Context(), c.Param("slug"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	if strings.Contains(c.GetHeader("Accept"), "application/json") {
		c.JSON(http.StatusOK, page)
		return
	}
	var buf bytes.Buffer
	if err := publicPageTmpl.Execute(&buf, page); err != nil {
		middleware.WriteError(c, apperror.Internal(err))
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", buf.Bytes())
}

func (h *PagesCampaignsHandler) ListCampaigns(c *gin.Context) {
	p := middleware.GetPrincipal(c)
	items, err := h.svc.ListCampaigns(c.Request.Context(), p.UserID, c.Param("wsId"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *PagesCampaignsHandler) CreateCampaign(c *gin.Context) {
	p := middleware.GetPrincipal(c)
	var input domain.CreateCampaignInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	camp, err := h.svc.CreateCampaign(c.Request.Context(), p.UserID, c.Param("wsId"), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, camp)
}

func (h *PagesCampaignsHandler) AddCampaignLink(c *gin.Context) {
	p := middleware.GetPrincipal(c)
	var input domain.AddCampaignLinkInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	camp, err := h.svc.AddCampaignLink(c.Request.Context(), p.UserID, c.Param("wsId"), c.Param("campaignId"), input, c.ClientIP())
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, camp)
}

func (h *PagesCampaignsHandler) DeleteCampaign(c *gin.Context) {
	p := middleware.GetPrincipal(c)
	if err := h.svc.DeleteCampaign(c.Request.Context(), p.UserID, c.Param("wsId"), c.Param("campaignId")); err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
