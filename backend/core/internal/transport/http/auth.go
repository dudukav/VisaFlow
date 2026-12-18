package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"visaflow/backend/core/internal/identity"
	"visaflow/backend/core/internal/shared"
	openapi "visaflow/backend/core/internal/transport/http/generated"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const (
	sessionCookieName = "visaflow_session"
	endSessionPath    = apiBasePath + "/auth/session"
	maxAuthBodySize   = 32 * 1024
)

type applicationOwners interface {
	IsOwner(ctx context.Context, applicationID, userID shared.ID) (bool, error)
}

type AuthHandler struct {
	openapi.Unimplemented
	service *identity.AuthService
	owners  applicationOwners
	logger  *slog.Logger
}

func NewAuthHandler(service *identity.AuthService, owners applicationOwners, logger *slog.Logger) *AuthHandler {
	return &AuthHandler{service: service, owners: owners, logger: logger}
}

func (h *AuthHandler) AuthenticateWithTelegram(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeProblem(w, r, http.StatusUnauthorized, "UNAUTHORIZED")
		return
	}

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAuthBodySize))
	decoder.DisallowUnknownFields()
	var body openapi.TelegramAuthRequest
	if err := decoder.Decode(&body); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		writeProblem(w, r, http.StatusUnauthorized, "UNAUTHORIZED")
		return
	}

	session, token, err := h.service.Login(r.Context(), body.InitData)
	if errors.Is(err, identity.ErrUnauthorized) {
		writeProblem(w, r, http.StatusUnauthorized, "UNAUTHORIZED")
		return
	}
	if err != nil {
		h.internalError(w, r, "start session")
		return
	}

	profile, err := userProfileResponse(session.User)
	if err != nil {
		h.internalError(w, r, "format user profile")
		return
	}
	http.SetCookie(w, sessionCookie(token, session.ExpiresAt))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(openapi.AuthSession{User: profile, ExpiresAt: session.ExpiresAt.UTC()})
}

func (h *AuthHandler) GetCurrentUser(w http.ResponseWriter, r *http.Request) {
	user, ok := r.Context().Value(currentUserKey{}).(identity.UserProfile)
	if !ok {
		writeProblem(w, r, http.StatusUnauthorized, "UNAUTHORIZED")
		return
	}

	profile, err := userProfileResponse(user)
	if err != nil {
		h.internalError(w, r, "format user profile")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(profile)
}

func (h *AuthHandler) EndSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := h.service.Logout(r.Context(), sessionToken(r)); err != nil {
		h.internalError(w, r, "end session")
		return
	}
	cookie := sessionCookie("", time.Unix(1, 0))
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

type currentUserKey struct{}

func (h *AuthHandler) SessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The generated router sets this marker only on operations that use sessionCookie.
		_, protected := r.Context().Value(openapi.SessionCookieScopes).([]string)
		applicationID := chi.URLParam(r, "applicationId")
		if (!protected && applicationID == "") || (r.Method == http.MethodDelete && r.URL.Path == endSessionPath) {
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Cache-Control", "no-store")
		user, err := h.service.Authenticate(r.Context(), sessionToken(r))
		if errors.Is(err, identity.ErrUnauthorized) {
			writeProblem(w, r, http.StatusUnauthorized, "UNAUTHORIZED")
			return
		}
		if err != nil {
			h.internalError(w, r, "read session")
			return
		}

		if applicationID != "" {
			id, err := uuid.Parse(applicationID)
			if err != nil {
				writeProblem(w, r, http.StatusBadRequest, "INVALID_APPLICATION_ID")
				return
			}
			owns, err := h.owners.IsOwner(r.Context(), shared.ID(id.String()), user.ID)
			if err != nil {
				h.internalError(w, r, "check application ownership")
				return
			}
			if !owns {
				writeProblem(w, r, http.StatusNotFound, "NOT_FOUND")
				return
			}
		}

		ctx := context.WithValue(r.Context(), currentUserKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func sessionToken(r *http.Request) string {
	if authorization := r.Header.Values("Authorization"); len(authorization) > 0 {
		if len(authorization) != 1 {
			return ""
		}
		parts := strings.Fields(authorization[0])
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			return ""
		}
		return parts[1]
	}

	cookies := r.CookiesNamed(sessionCookieName)
	if len(cookies) != 1 {
		return ""
	}
	return cookies[0].Value
}

func sessionCookie(token string, expiresAt time.Time) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     apiBasePath,
		Expires:  expiresAt.UTC(),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
}

func userProfileResponse(user identity.UserProfile) (openapi.UserProfile, error) {
	id, err := uuid.Parse(string(user.ID))
	if err != nil {
		return openapi.UserProfile{}, err
	}
	return openapi.UserProfile{
		Id:                  id,
		TelegramDisplayName: user.TelegramDisplayName,
		HasCurrentConsent:   user.HasCurrentConsent,
	}, nil
}

func (h *AuthHandler) internalError(w http.ResponseWriter, r *http.Request, operation string) {
	h.logger.ErrorContext(r.Context(), "authorization operation failed",
		slog.String("operation", operation), slog.String("request_id", requestIDFromContext(r.Context())))
	writeProblem(w, r, http.StatusInternalServerError, "INTERNAL_ERROR")
}

func writeProblem(w http.ResponseWriter, r *http.Request, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(openapi.Problem{
		Type:      "about:blank",
		Title:     http.StatusText(status),
		Status:    status,
		Code:      code,
		RequestId: requestIDFromContext(r.Context()),
	})
}
