package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dropzone/internal/middleware"
	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/services"
	"github.com/golang-jwt/jwt/v5"
)

type paymentHTTPStub struct{}

func (paymentHTTPStub) Pay(_ context.Context, id, buyer int64) (*models.Order, error) {
	if buyer != 1 {
		return nil, repositories.ErrOrderNotOwner
	}
	switch id {
	case 2:
		return nil, repositories.ErrOrderNotFound
	case 3:
		return nil, repositories.ErrOrderNotReserved
	case 4:
		return nil, services.ErrPaymentStopped
	}
	return &models.Order{ID: id, BuyerID: buyer, Status: models.OrderPaymentPending}, nil
}
func TestPaymentHTTP(t *testing.T) {
	secret := []byte("test-payment-secret-12345678901234567890")
	token := func(id string, role models.UserRole) string {
		t.Helper()
		now := time.Now()
		s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": id, "role": string(role), "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}).SignedString(secret)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	buyer := token("1", models.RoleBuyer)
	other := token("2", models.RoleBuyer)
	seller := token("3", models.RoleSeller)
	h := NewPaymentHandler(paymentHTTPStub{})
	mux := http.NewServeMux()
	mux.Handle("POST /orders/{id}/pay", middleware.Authenticate(secret)(middleware.RequireRole(models.RoleBuyer)(http.HandlerFunc(h.Pay))))
	for _, tc := range []struct {
		path, token string
		status      int
	}{{"/orders/1/pay", "", 401}, {"/orders/1/pay", seller, 403}, {"/orders/1/pay", other, 403}, {"/orders/abc/pay", buyer, 400}, {"/orders/1/pay", buyer, 202}, {"/orders/2/pay", buyer, 404}, {"/orders/3/pay", buyer, 409}, {"/orders/4/pay", buyer, 503}} {
		t.Run(tc.path+http.StatusText(tc.status), func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, tc.path, nil)
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if tc.status == 202 && w.Header().Get("Location") != "/orders/1" {
				t.Fatal(w.Header())
			}
		})
	}
}
