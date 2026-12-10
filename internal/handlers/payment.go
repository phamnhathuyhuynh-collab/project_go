package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"dropzone/internal/middleware"
	"dropzone/internal/models"
	"dropzone/internal/response"
	"dropzone/internal/services"
)

type PaymentService interface {
	Pay(context.Context, int64, int64) (*models.Order, error)
}
type PaymentHandler struct{ service PaymentService }

func NewPaymentHandler(service PaymentService) *PaymentHandler {
	return &PaymentHandler{service: service}
}

func (h *PaymentHandler) Pay(w http.ResponseWriter, r *http.Request) {
	identity, ok := middleware.IdentityFromContext(r.Context())
	if !ok {
		response.Error(w, http.StatusUnauthorized, "Authentification requise")
		return
	}
	id, ok := orderPathID(w, r)
	if !ok {
		return
	}
	order, err := h.service.Pay(r.Context(), id, identity.UserID)
	if errors.Is(err, services.ErrPaymentStopped) {
		response.Error(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		writeOrderError(w, err)
		return
	}
	w.Header().Set("Location", fmt.Sprintf("/orders/%d", order.ID))
	response.JSON(w, http.StatusAccepted, order)
}
