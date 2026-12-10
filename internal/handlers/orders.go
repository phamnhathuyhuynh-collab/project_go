package handlers

import (
	"context"
	"dropzone/internal/models"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"dropzone/internal/middleware"
	"dropzone/internal/repositories"
	"dropzone/internal/response"
	"dropzone/internal/services"
)

type OrderService interface {
	Reserve(context.Context, int64, int64) (*models.Order, error)
	Get(context.Context, int64, int64) (*models.Order, error)
	List(context.Context, int64, int, int) (services.OrderPage, error)
	Cancel(context.Context, int64, int64) (*models.Order, error)
}

type OrderHandler struct{ service OrderService }

func NewOrderHandler(service OrderService) *OrderHandler { return &OrderHandler{service: service} }

func (h *OrderHandler) Reserve(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	id, ok := orderPathID(w, r)
	if !ok {
		return
	}
	order, err := h.service.Reserve(r.Context(), id, identity.UserID)
	if err != nil {
		writeOrderError(w, err)
		return
	}
	w.Header().Set("Location", fmt.Sprintf("/orders/%d", order.ID))
	response.JSON(w, http.StatusCreated, order)
}

func (h *OrderHandler) Get(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	id, ok := orderPathID(w, r)
	if !ok {
		return
	}
	order, err := h.service.Get(r.Context(), id, identity.UserID)
	if err != nil {
		writeOrderError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, order)
}

func (h *OrderHandler) List(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	query := r.URL.Query()
	page, err := queryIntParam(query, "page", 1)
	if err != nil {
		writeOrderError(w, services.ErrInvalidOrderPagination)
		return
	}
	limit, err := queryIntParam(query, "limit", 20)
	if err != nil {
		writeOrderError(w, services.ErrInvalidOrderPagination)
		return
	}
	result, err := h.service.List(r.Context(), identity.UserID, page, limit)
	if err != nil {
		writeOrderError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, result)
}

func (h *OrderHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	id, ok := orderPathID(w, r)
	if !ok {
		return
	}
	order, err := h.service.Cancel(r.Context(), id, identity.UserID)
	if err != nil {
		writeOrderError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, order)
}

func orderPathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		response.Error(w, http.StatusBadRequest, "Identifiant invalide")
		return 0, false
	}
	return id, true
}

func writeOrderError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrInvalidOrderPagination):
		response.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, repositories.ErrDropNotFound), errors.Is(err, repositories.ErrOrderNotFound):
		response.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, repositories.ErrOrderNotOwner):
		response.Error(w, http.StatusForbidden, err.Error())
	case errors.Is(err, repositories.ErrOrderNotReserved), errors.Is(err, repositories.ErrOrderAlreadyExists), errors.Is(err, repositories.ErrOrderDropUnavailable):
		response.Error(w, http.StatusConflict, err.Error())
	default:
		response.Error(w, http.StatusInternalServerError, "Une erreur interne est survenue")
	}
}
