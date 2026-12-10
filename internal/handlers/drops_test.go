package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"dropzone/internal/middleware"
	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/services"
)

const dropTestSecret = "0123456789abcdef0123456789abcdef"

type fakeDropService struct {
	createdBy int64
	input     services.DropInput
	patch     services.DropPatch
	status    models.DropStatus
	page      int
	limit     int
	err       error
	drop      *models.Drop
	pageData  services.DropPage
	stats     models.DropStats
	deleted   bool
}

func (s *fakeDropService) Create(_ context.Context, sellerID int64, input services.DropInput) (*models.Drop, error) {
	s.createdBy, s.input = sellerID, input
	if s.err != nil {
		return nil, s.err
	}
	drop := &models.Drop{ID: 31, SellerID: sellerID, Product: input.Product, InitialStock: input.InitialStock, AvailableStock: input.InitialStock}
	return drop, nil
}

func (s *fakeDropService) Get(context.Context, int64) (*models.Drop, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.drop, nil
}

func (s *fakeDropService) List(_ context.Context, status models.DropStatus, page, limit int) (services.DropPage, error) {
	s.status, s.page, s.limit = status, page, limit
	if s.err != nil {
		return services.DropPage{}, s.err
	}
	return s.pageData, nil
}

func (s *fakeDropService) Update(_ context.Context, _, sellerID int64, patch services.DropPatch) (*models.Drop, error) {
	s.createdBy, s.patch = sellerID, patch
	if s.err != nil {
		return nil, s.err
	}
	return s.drop, nil
}

func (s *fakeDropService) Delete(context.Context, int64, int64) error {
	s.deleted = true
	return s.err
}

func (s *fakeDropService) Stats(context.Context, int64, int64) (models.DropStats, error) {
	if s.err != nil {
		return models.DropStats{}, s.err
	}
	return s.stats, nil
}

func signedRoleToken(t *testing.T, id int64, role models.UserRole) string {
	t.Helper()
	now := time.Now()
	claims := jwt.MapClaims{
		"sub":  fmt.Sprint(id),
		"role": string(role),
		"iat":  now.Unix(),
		"exp":  now.Add(time.Hour).Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(dropTestSecret))
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func dropMux(service DropService) *http.ServeMux {
	handler := NewDropHandler(service)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /drops", handler.List)
	mux.HandleFunc("GET /drops/{id}", handler.Get)
	sellerOnly := func(next http.Handler) http.Handler {
		return middleware.Authenticate([]byte(dropTestSecret))(
			middleware.RequireRole(models.RoleSeller)(next),
		)
	}
	mux.Handle("POST /drops", sellerOnly(http.HandlerFunc(handler.Create)))
	mux.Handle("PATCH /drops/{id}", sellerOnly(http.HandlerFunc(handler.Update)))
	mux.Handle("DELETE /drops/{id}", sellerOnly(http.HandlerFunc(handler.Delete)))
	mux.Handle("GET /drops/{id}/stats", sellerOnly(http.HandlerFunc(handler.Stats)))
	return mux
}

func TestDropHTTPAuthorizationAndCreate(t *testing.T) {
	tests := []struct {
		name       string
		token      string
		body       string
		serviceErr error
		wantStatus int
	}{
		{name: "seller creates", token: signedRoleToken(t, 73, models.RoleSeller), wantStatus: http.StatusCreated},
		{name: "no JWT", wantStatus: http.StatusUnauthorized},
		{name: "buyer cannot create", token: signedRoleToken(t, 74, models.RoleBuyer), wantStatus: http.StatusForbidden},
		{name: "forged seller id rejected", token: signedRoleToken(t, 73, models.RoleSeller), body: `{"seller_id":999,"product":"Sneakers","price_cents":12000,"initial_stock":5,"opens_at":"2030-01-01T10:00:00Z"}`, wantStatus: http.StatusBadRequest},
		{name: "invalid fields", token: signedRoleToken(t, 73, models.RoleSeller), serviceErr: services.ErrInvalidDrop, wantStatus: http.StatusUnprocessableEntity},
	}
	body := `{"product":"Sneakers","description":"Paire","price_cents":12000,"initial_stock":5,"opens_at":"2030-01-01T10:00:00Z"}`
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeDropService{err: test.serviceErr}
			requestBody := body
			if test.body != "" {
				requestBody = test.body
			}
			request := httptest.NewRequest(http.MethodPost, "/drops", strings.NewReader(requestBody))
			if test.token != "" {
				request.Header.Set("Authorization", "Bearer "+test.token)
			}
			response := httptest.NewRecorder()
			dropMux(service).ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("statut = %d, attendu %d : %s", response.Code, test.wantStatus, response.Body.String())
			}
			if test.wantStatus == http.StatusCreated {
				if response.Header().Get("Location") != "/drops/31" || service.createdBy != 73 || service.input.InitialStock != 5 {
					t.Fatalf("création incorrecte : Location=%q service=%#v", response.Header().Get("Location"), service)
				}
				var drop models.Drop
				if err := json.Unmarshal(response.Body.Bytes(), &drop); err != nil || drop.AvailableStock != drop.InitialStock {
					t.Fatalf("stock initial non conservé : %#v, err=%v", drop, err)
				}
			}
		})
	}
}

func TestDropListHTTPValidationAndPagination(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{name: "default pagination", path: "/drops", wantStatus: http.StatusOK},
		{name: "filtered page", path: "/drops?status=live&page=2&limit=10", wantStatus: http.StatusOK},
		{name: "single item", path: "/drops?page=1&limit=1", wantStatus: http.StatusOK},
		{name: "invalid status", path: "/drops?status=unknown", wantStatus: http.StatusBadRequest},
		{name: "invalid page", path: "/drops?page=zero", wantStatus: http.StatusBadRequest},
		{name: "empty page", path: "/drops?page=", wantStatus: http.StatusBadRequest},
		{name: "repeated page", path: "/drops?page=1&page=2", wantStatus: http.StatusBadRequest},
		{name: "empty status", path: "/drops?status=", wantStatus: http.StatusBadRequest},
		{name: "limit too high", path: "/drops?limit=101", wantStatus: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeDropService{pageData: services.DropPage{Items: []models.Drop{}, Page: 2, Limit: 10, Total: 21}}
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			response := httptest.NewRecorder()
			dropMux(service).ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("statut = %d, attendu %d : %s", response.Code, test.wantStatus, response.Body.String())
			}
			if test.name == "filtered page" && (service.status != models.DropLive || service.page != 2 || service.limit != 10) {
				t.Fatalf("paramètres transmis incorrects : %#v", service)
			}
		})
	}
}

func TestDropHTTPErrorMappingAndPatch(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		serviceErr error
		wantStatus int
	}{
		{name: "other owner", method: http.MethodPatch, path: "/drops/31", body: `{"product":"Updated"}`, serviceErr: repositories.ErrDropNotOwner, wantStatus: http.StatusForbidden},
		{name: "opened drop", method: http.MethodPatch, path: "/drops/31", body: `{"product":"Updated"}`, serviceErr: repositories.ErrDropAlreadyOpen, wantStatus: http.StatusConflict},
		{name: "missing drop", method: http.MethodGet, path: "/drops/31", serviceErr: repositories.ErrDropNotFound, wantStatus: http.StatusNotFound},
		{name: "invalid path id", method: http.MethodGet, path: "/drops/nope", wantStatus: http.StatusBadRequest},
		{name: "delete", method: http.MethodDelete, path: "/drops/31", wantStatus: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeDropService{err: test.serviceErr, drop: &models.Drop{ID: 31}}
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer "+signedRoleToken(t, 73, models.RoleSeller))
			response := httptest.NewRecorder()
			dropMux(service).ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("statut = %d, attendu %d : %s", response.Code, test.wantStatus, response.Body.String())
			}
			if test.wantStatus == http.StatusNoContent && response.Body.Len() != 0 {
				t.Fatalf("DELETE doit renvoyer un corps vide : %s", response.Body.String())
			}
		})
	}
}

func TestDropStatsHTTP(t *testing.T) {
	service := &fakeDropService{stats: models.DropStats{InitialStock: 10, Reserved: 1, PaymentPending: 2, Paid: 3, Remaining: 4, RevenueCents: 36000}}
	request := httptest.NewRequest(http.MethodGet, "/drops/31/stats", nil)
	request.Header.Set("Authorization", "Bearer "+signedRoleToken(t, 73, models.RoleSeller))
	response := httptest.NewRecorder()
	dropMux(service).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("statut = %d, attendu 200 : %s", response.Code, response.Body.String())
	}
	var stats models.DropStats
	if err := json.Unmarshal(response.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Paid != 3 || stats.RevenueCents != 36000 || stats.Remaining != 4 {
		t.Fatalf("statistiques incorrectes : %#v", stats)
	}
}
