package http

import (
	"log/slog"
	"net/http"

	openapi "visaflow/backend/core/internal/transport/http/generated"

	"github.com/go-chi/chi/v5"
)

const apiBasePath = "/api/v1"

func NewRouter(logger *slog.Logger, handler openapi.ServerInterface, middlewares ...openapi.MiddlewareFunc) http.Handler {
	router := chi.NewRouter()
	router.Use(requestIDMiddleware)
	router.Use(accessLogMiddleware(logger))
	router.Use(recoveryMiddleware(logger))

	router.Get("/health", healthHandler)

	return openapi.HandlerWithOptions(handler, openapi.ChiServerOptions{
		BaseURL:     apiBasePath,
		BaseRouter:  router,
		Middlewares: middlewares,
	})
}

func healthHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}
