package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
	"dropzone/internal/response"
	"dropzone/internal/services"
)

type AuthService interface {
	Register(context.Context, string, string, models.UserRole) (*models.User, error)
	Login(context.Context, string, string) (string, error)
}

// AuthHandler traite l'inscription et la connexion.
type AuthHandler struct{ service AuthService }

func NewAuthHandler(service AuthService) *AuthHandler {
	return &AuthHandler{service: service}
}

type registerRequest struct {
	Email    string          `json:"email"`
	Password string          `json:"password"`
	Role     models.UserRole `json:"role"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type userResponse struct {
	ID    int64           `json:"id"`
	Email string          `json:"email"`
	Role  models.UserRole `json:"role"`
}

func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var input registerRequest
	if err := decodeJSON(w, r, &input); err != nil {
		response.Error(w, http.StatusBadRequest, "Corps JSON invalide")
		return
	}

	user, err := h.service.Register(r.Context(), input.Email, input.Password, input.Role)
	if err != nil {
		switch {
		case errors.Is(err, repositories.ErrDuplicateEmail):
			response.Error(w, http.StatusConflict, "Cette adresse e-mail est déjà utilisée")
		case errors.Is(err, services.ErrInvalidEmail), errors.Is(err, services.ErrInvalidRole), errors.Is(err, services.ErrInvalidPassword):
			response.Error(w, http.StatusUnprocessableEntity, err.Error())
		default:
			response.Error(w, http.StatusInternalServerError, "Une erreur interne est survenue")
		}
		return
	}

	response.JSON(w, http.StatusCreated, userResponse{ID: user.ID, Email: user.Email, Role: user.Role})
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var input loginRequest
	if err := decodeJSON(w, r, &input); err != nil {
		response.Error(w, http.StatusBadRequest, "Corps JSON invalide")
		return
	}

	token, err := h.service.Login(r.Context(), input.Email, input.Password)
	if err != nil {
		if errors.Is(err, services.ErrInvalidCredentials) {
			response.Error(w, http.StatusUnauthorized, "Identifiants invalides")
			return
		}
		response.Error(w, http.StatusInternalServerError, "Une erreur interne est survenue")
		return
	}
	response.JSON(w, http.StatusOK, map[string]string{"token": token, "token_type": "Bearer"})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("plusieurs valeurs JSON ou contenu invalide")
	}
	return nil
}
