package handlers

import (
	"net/http"

	"dropzone/internal/response"
)

// Health répond avec l'état minimal de l'API.
func Health(w http.ResponseWriter, _ *http.Request) {
	response.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
