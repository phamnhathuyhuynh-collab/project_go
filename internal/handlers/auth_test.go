package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/services"
)

type fakeAuthService struct {
	user        *models.User
	token       string
	registerErr error
	loginErr    error
}

func (s fakeAuthService) Register(context.Context, string, string, models.UserRole) (*models.User, error) {
	return s.user, s.registerErr
}

func (s fakeAuthService) Login(context.Context, string, string) (string, error) {
	return s.token, s.loginErr
}

func TestRegisterHandler(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		service    fakeAuthService
		wantStatus int
		wantError  string
	}{
		{
			name:       "created buyer",
			body:       `{"email":"buyer@example.com","password":"ExamplePassword123!","role":"buyer"}`,
			service:    fakeAuthService{user: &models.User{ID: 1, Email: "buyer@example.com", PasswordHash: "must-not-leak", Role: models.RoleBuyer}},
			wantStatus: http.StatusCreated,
		},
		{name: "malformed JSON", body: `{`, wantStatus: http.StatusBadRequest, wantError: "Bad Request"},
		{
			name:       "duplicate email",
			body:       `{"email":"buyer@example.com","password":"ExamplePassword123!","role":"buyer"}`,
			service:    fakeAuthService{registerErr: repositories.ErrDuplicateEmail},
			wantStatus: http.StatusConflict, wantError: "Conflict",
		},
		{
			name:       "invalid details",
			body:       `{"email":"bad","password":"short","role":"buyer"}`,
			service:    fakeAuthService{registerErr: services.ErrInvalidEmail},
			wantStatus: http.StatusUnprocessableEntity, wantError: "Unprocessable Entity",
		},
		{
			name:       "internal failure",
			body:       `{"email":"buyer@example.com","password":"ExamplePassword123!","role":"buyer"}`,
			service:    fakeAuthService{registerErr: errors.New("database detail")},
			wantStatus: http.StatusInternalServerError, wantError: "Internal Server Error",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewAuthHandler(test.service)
			request := httptest.NewRequest(http.MethodPost, "/auth/register", strings.NewReader(test.body))
			response := httptest.NewRecorder()
			handler.Register(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("statut = %d, attendu %d : %s", response.Code, test.wantStatus, response.Body.String())
			}
			if test.wantError != "" {
				var body map[string]string
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body["error"] != test.wantError || body["message"] == "" {
					t.Fatalf("corps d'erreur inattendu : %#v", body)
				}
				if strings.Contains(response.Body.String(), "database detail") {
					t.Fatal("le détail interne a été exposé")
				}
				return
			}

			if strings.Contains(response.Body.String(), "password_hash") || strings.Contains(response.Body.String(), "must-not-leak") {
				t.Fatalf("le hash a fuité dans la réponse : %s", response.Body.String())
			}
			var body userResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.ID != 1 || body.Email != "buyer@example.com" || body.Role != models.RoleBuyer {
				t.Fatalf("réponse d'inscription inattendue : %#v", body)
			}
		})
	}
}

func TestLoginHandler(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		service    fakeAuthService
		wantStatus int
	}{
		{name: "login success", body: `{"email":"buyer@example.com","password":"ExamplePassword123!"}`, service: fakeAuthService{token: "signed-token"}, wantStatus: http.StatusOK},
		{name: "bad password", body: `{"email":"buyer@example.com","password":"incorrect"}`, service: fakeAuthService{loginErr: services.ErrInvalidCredentials}, wantStatus: http.StatusUnauthorized},
		{name: "unknown user uses same error", body: `{"email":"missing@example.com","password":"incorrect"}`, service: fakeAuthService{loginErr: services.ErrInvalidCredentials}, wantStatus: http.StatusUnauthorized},
		{name: "malformed JSON", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "internal error", body: `{"email":"buyer@example.com","password":"secret"}`, service: fakeAuthService{loginErr: errors.New("database detail")}, wantStatus: http.StatusInternalServerError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewAuthHandler(test.service)
			request := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(test.body))
			response := httptest.NewRecorder()
			handler.Login(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("statut = %d, attendu %d : %s", response.Code, test.wantStatus, response.Body.String())
			}
			if test.wantStatus == http.StatusOK {
				var body map[string]string
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body["token"] != "signed-token" || body["token_type"] != "Bearer" {
					t.Fatalf("réponse de connexion inattendue : %#v", body)
				}
			}
			if test.wantStatus == http.StatusUnauthorized && !strings.Contains(response.Body.String(), "Identifiants invalides") {
				t.Fatalf("le message d'erreur ne doit pas révéler le motif : %s", response.Body.String())
			}
			if strings.Contains(response.Body.String(), "database detail") {
				t.Fatal("le détail interne a été exposé")
			}
		})
	}
}
