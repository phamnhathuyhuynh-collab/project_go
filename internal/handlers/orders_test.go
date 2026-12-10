package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"dropzone/internal/middleware"
	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/services"
)

type orderHTTPStub struct{}

func (orderHTTPStub) Reserve(_ context.Context, dropID, buyerID int64) (*models.Order, error) {
	if dropID == 2 {
		return nil, repositories.ErrOrderDropUnavailable
	}
	return &models.Order{ID: 1, DropID: dropID, BuyerID: buyerID, Status: models.OrderReserved}, nil
}
func (orderHTTPStub) Get(_ context.Context, id, userID int64) (*models.Order, error) {
	if id == 2 {
		return nil, repositories.ErrOrderNotFound
	}
	if userID != 1 {
		return nil, repositories.ErrOrderNotOwner
	}
	return &models.Order{ID: id, BuyerID: userID, Status: models.OrderReserved}, nil
}
func (orderHTTPStub) List(_ context.Context, _ int64, page, limit int) (services.OrderPage, error) {
	if limit > 100 {
		return services.OrderPage{}, services.ErrInvalidOrderPagination
	}
	return services.OrderPage{Items: []models.Order{}, Page: page, Limit: limit}, nil
}
func (orderHTTPStub) Cancel(_ context.Context, id, buyerID int64) (*models.Order, error) {
	if buyerID != 1 {
		return nil, repositories.ErrOrderNotOwner
	}
	if id == 2 {
		return nil, repositories.ErrOrderNotReserved
	}
	return &models.Order{ID: id, BuyerID: buyerID, Status: models.OrderCancelled}, nil
}

func TestOrderHTTPRoutes(t *testing.T) {
	secret := []byte("test-secret-orders-12345678901234567890")
	makeToken := func(id string, role models.UserRole) string {
		t.Helper()
		now := time.Now()
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
			"sub": id, "role": string(role), "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		}).SignedString(secret)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	buyer := makeToken("1", models.RoleBuyer)
	other := makeToken("2", models.RoleBuyer)
	seller := makeToken("3", models.RoleSeller)
	h := NewOrderHandler(orderHTTPStub{})
	auth := middleware.Authenticate(secret)
	role := middleware.RequireRole(models.RoleBuyer)
	mux := http.NewServeMux()
	mux.Handle("POST /drops/{id}/orders", auth(role(http.HandlerFunc(h.Reserve))))
	mux.Handle("GET /orders/{id}", auth(role(http.HandlerFunc(h.Get))))
	mux.Handle("GET /me/orders", auth(http.HandlerFunc(h.List)))
	mux.Handle("POST /orders/{id}/cancel", auth(role(http.HandlerFunc(h.Cancel))))
	for _, tc := range []struct {
		method, path, token string
		want                int
	}{
		{"POST", "/drops/1/orders", "", 401},
		{"POST", "/drops/1/orders", seller, 403},
		{"POST", "/drops/1/orders", buyer, 201},
		{"POST", "/drops/2/orders", buyer, 409},
		{"POST", "/drops/abc/orders", buyer, 400},
		{"GET", "/orders/1", buyer, 200},
		{"GET", "/orders/1", other, 403},
		{"GET", "/orders/2", buyer, 404},
		{"GET", "/me/orders", seller, 200},
		{"GET", "/me/orders?limit=101", buyer, 400},
		{"GET", "/me/orders?page=0", buyer, 400},
		{"POST", "/orders/1/cancel", buyer, 200},
		{"POST", "/orders/1/cancel", other, 403},
		{"POST", "/orders/2/cancel", buyer, 409},
	} {
		t.Run(tc.method+" "+tc.path+" "+http.StatusText(tc.want), func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d attendu=%d corps=%s", w.Code, tc.want, w.Body.String())
			}
			if tc.want == 201 && w.Header().Get("Location") != "/orders/1" {
				t.Fatalf("Location invalide : %s", w.Header().Get("Location"))
			}
		})
	}
}
