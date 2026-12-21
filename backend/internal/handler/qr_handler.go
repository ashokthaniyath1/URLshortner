package handler

import (
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/middleware"
	"github.com/ashok/make-the-link-little/backend/internal/service"
)

// QRHandler exposes HTTP endpoints for persisted Dynamic QR codes and Bulk CSV link uploads.
type QRHandler struct {
	svc *service.QRService
}

// NewQRHandler constructs a QRHandler.
func NewQRHandler(svc *service.QRService) *QRHandler {
	return &QRHandler{svc: svc}
}

// ListQRCodes handles GET /api/v1/workspaces/:wsId/qrcodes.
func (h *QRHandler) ListQRCodes(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	items, err := h.svc.ListQRCodes(c.Request.Context(), principal.UserID, c.Param("wsId"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// CreateQRCode handles POST /api/v1/workspaces/:wsId/qrcodes.
func (h *QRHandler) CreateQRCode(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	var input domain.CreateQRCodeInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	qr, err := h.svc.CreateQRCode(c.Request.Context(), principal.UserID, c.Param("wsId"), input, c.ClientIP())
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, qr)
}

// UpdateQRCode handles PATCH /api/v1/workspaces/:wsId/qrcodes/:qrId.
func (h *QRHandler) UpdateQRCode(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	var input domain.UpdateQRCodeInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	qr, err := h.svc.UpdateQRCode(c.Request.Context(), principal.UserID, c.Param("wsId"), c.Param("qrId"), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, qr)
}

// DeleteQRCode handles DELETE /api/v1/workspaces/:wsId/qrcodes/:qrId.
func (h *QRHandler) DeleteQRCode(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	if err := h.svc.DeleteQRCode(c.Request.Context(), principal.UserID, c.Param("wsId"), c.Param("qrId")); err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

type bulkJSONInput struct {
	Filename   string `json:"filename"`
	CSVContent string `json:"csv_content"`
}

// UploadBulkCSV handles POST /api/v1/workspaces/:wsId/links/bulk.
// Supports either multipart/form-data (field "file") or JSON {filename, csv_content}.
func (h *QRHandler) UploadBulkCSV(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	var (
		filename string
		reader   io.Reader
	)

	ct := strings.ToLower(c.ContentType())
	if strings.Contains(ct, "multipart/form-data") {
		fileHeader, err := c.FormFile("file")
		if err != nil {
			middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidCSV, "Multipart form must include a 'file' CSV field.", "file"))
			return
		}
		if fileHeader.Size > 2<<20 {
			middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidCSV, "CSV file must be 2 MB or smaller.", "file"))
			return
		}
		f, err := fileHeader.Open()
		if err != nil {
			middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidCSV, "Could not open uploaded CSV file.", "file"))
			return
		}
		defer func() { _ = f.Close() }()
		filename = fileHeader.Filename
		reader = f
	} else {
		var body bulkJSONInput
		if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.CSVContent) == "" {
			middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidCSV, "Provide a CSV file or non-empty 'csv_content' JSON string.", "csv_content"))
			return
		}
		filename = body.Filename
		reader = strings.NewReader(body.CSVContent)
	}

	job, err := h.svc.ProcessBulkCSV(c.Request.Context(), principal.UserID, c.Param("wsId"), filename, reader, c.ClientIP())
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, job)
}

// ListBulkJobs handles GET /api/v1/workspaces/:wsId/links/bulk.
func (h *QRHandler) ListBulkJobs(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	items, err := h.svc.ListBulkJobs(c.Request.Context(), principal.UserID, c.Param("wsId"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}
