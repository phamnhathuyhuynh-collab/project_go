package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"dropzone/internal/middleware"
	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/response"
	"dropzone/internal/services"
)

type DropService interface {
	Create(context.Context, int64, services.DropInput) (*models.Drop, error)
	Get(context.Context, int64) (*models.Drop, error)
	List(context.Context, models.DropStatus, int, int) (services.DropPage, error)
	Update(context.Context, int64, int64, services.DropPatch) (*models.Drop, error)
	Delete(context.Context, int64, int64) error
	Stats(context.Context, int64, int64) (models.DropStats, error)
}

type DropHandler struct{ service DropService }

func NewDropHandler(service DropService) *DropHandler { return &DropHandler{service: service} }

type createDropRequest struct {
	Product      string     `json:"product"`
	Description  string     `json:"description"`
	PriceCents   int64      `json:"price_cents"`
	InitialStock int64      `json:"initial_stock"`
	OpensAt      time.Time  `json:"opens_at"`
	ClosesAt     *time.Time `json:"closes_at"`
}

type updateDropRequest struct {
	Product      *string         `json:"product"`
	Description  *string         `json:"description"`
	PriceCents   *int64          `json:"price_cents"`
	InitialStock *int64          `json:"initial_stock"`
	OpensAt      *time.Time      `json:"opens_at"`
	ClosesAt     json.RawMessage `json:"closes_at"`
}

func (h *DropHandler) List(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	page, err := queryIntParam(query, "page", 1)
	if err != nil {
		response.Error(w, http.StatusBadRequest, "Le paramètre page doit être un entier positif")
		return
	}
	limit, err := queryIntParam(query, "limit", 20)
	if err != nil {
		response.Error(w, http.StatusBadRequest, "Le paramètre limit doit être un entier positif")
		return
	}
	if limit > 100 {
		response.Error(w, http.StatusBadRequest, "Le paramètre limit ne peut pas dépasser 100")
		return
	}
	if (page - 1) > int(^uint(0)>>1)/limit {
		response.Error(w, http.StatusBadRequest, "Le paramètre page est trop grand")
		return
	}

	status := models.DropStatus("")
	if values, exists := query["status"]; exists {
		if len(values) != 1 || values[0] == "" {
			response.Error(w, http.StatusBadRequest, "Le paramètre status est invalide")
			return
		}
		status = models.DropStatus(values[0])
	}
	if status != "" && status != models.DropUpcoming && status != models.DropLive && status != models.DropSoldOut && status != models.DropClosed {
		response.Error(w, http.StatusBadRequest, "Le paramètre status est invalide")
		return
	}
	result, err := h.service.List(r.Context(), status, page, limit)
	if err != nil {
		writeDropError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, result)
}

func (h *DropHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	drop, err := h.service.Get(r.Context(), id)
	if err != nil {
		writeDropError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, drop)
}

func (h *DropHandler) Create(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	var input createDropRequest
	if err := decodeJSON(w, r, &input); err != nil {
		response.Error(w, http.StatusBadRequest, "Corps JSON invalide")
		return
	}
	drop, err := h.service.Create(r.Context(), identity.UserID, services.DropInput{
		Product: input.Product, Description: input.Description, PriceCents: input.PriceCents,
		InitialStock: input.InitialStock, OpensAt: input.OpensAt, ClosesAt: input.ClosesAt,
	})
	if err != nil {
		writeDropError(w, err)
		return
	}
	w.Header().Set("Location", fmt.Sprintf("/drops/%d", drop.ID))
	response.JSON(w, http.StatusCreated, drop)
}

func (h *DropHandler) Update(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var input updateDropRequest
	if err := decodeJSON(w, r, &input); err != nil {
		response.Error(w, http.StatusBadRequest, "Corps JSON invalide")
		return
	}
	patch := services.DropPatch{
		Product: input.Product, Description: input.Description, PriceCents: input.PriceCents,
		InitialStock: input.InitialStock, OpensAt: input.OpensAt,
	}
	if len(input.ClosesAt) > 0 {
		patch.ClosesAtSet = true
		if !bytes.Equal(bytes.TrimSpace(input.ClosesAt), []byte("null")) {
			var closesAt time.Time
			if err := json.Unmarshal(input.ClosesAt, &closesAt); err != nil {
				response.Error(w, http.StatusBadRequest, "Le champ closes_at doit être une date RFC3339 ou null")
				return
			}
			patch.ClosesAt = &closesAt
		}
	}
	drop, err := h.service.Update(r.Context(), id, identity.UserID, patch)
	if err != nil {
		writeDropError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, drop)
}

func (h *DropHandler) Delete(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.service.Delete(r.Context(), id, identity.UserID); err != nil {
		writeDropError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *DropHandler) Stats(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	stats, err := h.service.Stats(r.Context(), id, identity.UserID)
	if err != nil {
		writeDropError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, stats)
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		response.Error(w, http.StatusBadRequest, "Identifiant de drop invalide")
		return 0, false
	}
	return id, true
}

func queryIntParam(query map[string][]string, key string, fallback int) (int, error) {
	values, exists := query[key]
	if !exists {
		return fallback, nil
	}
	if len(values) != 1 || values[0] == "" {
		return 0, errors.New("valeur entière invalide")
	}
	parsed, err := strconv.Atoi(values[0])
	if err != nil || parsed < 1 {
		return 0, errors.New("valeur entière invalide")
	}
	return parsed, nil
}

func writeDropError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrInvalidDrop), errors.Is(err, repositories.ErrDropInvalidState):
		response.Error(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, repositories.ErrDropNotFound), errors.Is(err, sql.ErrNoRows):
		response.Error(w, http.StatusNotFound, "Drop introuvable")
	case errors.Is(err, repositories.ErrDropNotOwner):
		response.Error(w, http.StatusForbidden, "Vous n'êtes pas propriétaire de ce drop")
	case errors.Is(err, repositories.ErrDropAlreadyOpen):
		response.Error(w, http.StatusConflict, "Le drop est déjà ouvert")
	case errors.Is(err, repositories.ErrDropStockConflict):
		response.Error(w, http.StatusConflict, "Le nouveau stock est inférieur aux paires déjà attribuées")
	default:
		response.Error(w, http.StatusInternalServerError, "Une erreur interne est survenue")
	}
}
