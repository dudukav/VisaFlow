package postgres_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	applicationpostgres "visaflow/backend/core/internal/application/postgres"
	"visaflow/backend/core/internal/identity"
	identitypostgres "visaflow/backend/core/internal/identity/postgres"
	"visaflow/backend/core/internal/platform/postgres"
	transporthttp "visaflow/backend/core/internal/transport/http"
	openapi "visaflow/backend/core/internal/transport/http/generated"
)

const (
	apiPath          = "/api/v1"
	authPath         = apiPath + "/auth/telegram"
	testTelegramKey  = "synthetic-bot-token"
	testTelegramName = "Synthetic Telegram User"
)

type applicationRoute struct{ *transporthttp.AuthHandler }

func (applicationRoute) GetApplication(w http.ResponseWriter, _ *http.Request, _ openapi.ApplicationId) {
	w.WriteHeader(http.StatusNoContent)
}

func TestTelegramAuthAndApplicationOwnership(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := openTestSchema(t, ctx)
	if err := postgres.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1793491200, 0).UTC()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	auth := identity.NewAuthService(
		identitypostgres.NewSessions(db),
		identity.NewTelegramVerifier(testTelegramKey, false),
		func() time.Time { return now },
	)
	api := transporthttp.NewAuthHandler(auth, applicationpostgres.NewOwners(db), logger)
	router := transporthttp.NewRouter(logger, applicationRoute{api}, api.SessionMiddleware)

	ownerData := telegramLoginData(100003, now)
	rejected := []string{
		"invalid",
		strings.Replace(ownerData, "100003", "100005", 1),
		telegramLoginData(100003, now.Add(-10*time.Minute)),
	}
	for _, data := range rejected {
		assertProblem(t, loginRequest(t, router, data), http.StatusUnauthorized, "UNAUTHORIZED")
	}
	var beforeLogin int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&beforeLogin); err != nil || beforeLogin != 0 {
		t.Fatalf("invalid logins created users: count = %d, error = %v", beforeLogin, err)
	}

	owner, cookie := assertLogin(t, loginRequest(t, router, ownerData))
	if owner.User.TelegramDisplayName != testTelegramName || !owner.ExpiresAt.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("unexpected session response: %+v", owner)
	}
	rawToken, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil || len(rawToken) != 32 {
		t.Fatal("expected an opaque 32-byte session token")
	}
	hash := sha256.Sum256(rawToken)
	var storedHash []byte
	if err := db.QueryRowContext(ctx, "SELECT token_hash FROM sessions WHERE user_id = $1", owner.User.Id).Scan(&storedHash); err != nil ||
		!bytes.Equal(hash[:], storedHash) {
		t.Fatalf("session token hash was not stored: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO applications (
			id, owner_id, country_code, visa_type, purpose, trip_starts_on, trip_ends_on, submission_city_code,
			applicant_date_of_birth, employment_status, access_mode, status, created_at, updated_at
		) VALUES (
			$1, $2, 'IT', 'tourist', 'tourism', '2027-06-10', '2027-06-20', 'moscow',
			'1990-01-01', 'employed', 'organizer_only', 'draft', $3, $3
		)
	`, "11111111-1111-4111-8111-111111111111", owner.User.Id, now); err != nil {
		t.Fatal(err)
	}
	_, other := assertLogin(t, loginRequest(t, router, telegramLoginData(100004, now)))

	me := makeAuthRequest(router, http.MethodGet, apiPath+"/me", cookie, "")
	assertStatus(t, me, http.StatusOK)
	var profile openapi.UserProfile
	if err := json.Unmarshal(me.Body.Bytes(), &profile); err != nil || profile.Id != owner.User.Id {
		t.Fatalf("profile response does not match signed-in user: %v", err)
	}
	assertStatus(t, makeAuthRequest(router, http.MethodGet, apiPath+"/me", nil, "Bearer "+cookie.Value), http.StatusOK)
	assertProblem(t, makeAuthRequest(router, http.MethodGet, apiPath+"/me", cookie, "Bearer invalid"), http.StatusUnauthorized, "UNAUTHORIZED")

	application := apiPath + "/applications/11111111-1111-4111-8111-111111111111"
	assertStatus(t, makeAuthRequest(router, http.MethodGet, application, cookie, ""), http.StatusNoContent)
	urn := apiPath + "/applications/urn:uuid:11111111-1111-4111-8111-111111111111"
	assertStatus(t, makeAuthRequest(router, http.MethodGet, urn, cookie, ""), http.StatusNoContent)
	assertProblem(t, makeAuthRequest(router, http.MethodGet, application, nil, ""), http.StatusUnauthorized, "UNAUTHORIZED")
	assertProblem(t, makeAuthRequest(router, http.MethodGet, application, other, ""), http.StatusNotFound, "NOT_FOUND")
	assertProblem(t, makeAuthRequest(router, http.MethodGet, application+"/documents", other, ""), http.StatusNotFound, "NOT_FOUND")
	missing := apiPath + "/applications/22222222-2222-4222-8222-222222222222"
	assertProblem(t, makeAuthRequest(router, http.MethodGet, missing, other, ""), http.StatusNotFound, "NOT_FOUND")

	logout := makeAuthRequest(router, http.MethodDelete, apiPath+"/auth/session", cookie, "")
	assertStatus(t, logout, http.StatusNoContent)
	cleared := logout.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != cookie.Name || cleared[0].Path != cookie.Path || cleared[0].MaxAge != -1 {
		t.Fatal("logout did not expire the session cookie")
	}
	assertStatus(t, makeAuthRequest(router, http.MethodDelete, apiPath+"/auth/session", nil, ""), http.StatusNoContent)
	assertProblem(t, makeAuthRequest(router, http.MethodGet, apiPath+"/me", cookie, ""), http.StatusUnauthorized, "UNAUTHORIZED")

	now = now.Add(24 * time.Hour)
	assertProblem(t, makeAuthRequest(router, http.MethodGet, apiPath+"/me", other, ""), http.StatusUnauthorized, "UNAUTHORIZED")
	if strings.Contains(logs.String(), ownerData) || strings.Contains(logs.String(), cookie.Value) {
		t.Fatal("request logs contain credentials")
	}
}

func TestLocalSessionCannotBeUsedOutsideLocalMode(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := openTestSchema(t, ctx)
	if err := postgres.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	store := identitypostgres.NewSessions(db)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	owners := applicationpostgres.NewOwners(db)
	local := transporthttp.NewAuthHandler(identity.NewAuthService(store, identity.NewTelegramVerifier("", true), time.Now), owners, logger)
	production := transporthttp.NewAuthHandler(identity.NewAuthService(store, identity.NewTelegramVerifier("", false), time.Now), owners, logger)
	localRouter := transporthttp.NewRouter(logger, local, local.SessionMiddleware)
	productionRouter := transporthttp.NewRouter(logger, production, production.SessionMiddleware)

	_, cookie := assertLogin(t, loginRequest(t, localRouter, "visaflow-local-fixture"))
	assertProblem(t, loginRequest(t, productionRouter, "visaflow-local-fixture"), http.StatusUnauthorized, "UNAUTHORIZED")
	assertProblem(t, makeAuthRequest(productionRouter, http.MethodGet, apiPath+"/me", cookie, ""), http.StatusUnauthorized, "UNAUTHORIZED")
}

func telegramLoginData(telegramID int64, issuedAt time.Time) string {
	authDate := strconv.FormatInt(issuedAt.Unix(), 10)
	user := fmt.Sprintf(`{"id":%d,"first_name":"%s"}`, telegramID, testTelegramName)
	key := hmac.New(sha256.New, []byte("WebAppData"))
	key.Write([]byte(testTelegramKey))
	sig := hmac.New(sha256.New, key.Sum(nil))
	sig.Write([]byte("auth_date=" + authDate + "\nuser=" + user))
	return url.Values{
		"auth_date": {authDate}, "user": {user}, "hash": {hex.EncodeToString(sig.Sum(nil))},
	}.Encode()
}

func loginRequest(t *testing.T, handler http.Handler, initData string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(openapi.TelegramAuthRequest{InitData: initData})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, authPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func makeAuthRequest(handler http.Handler, method, path string, cookie *http.Cookie, authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func assertLogin(t *testing.T, res *httptest.ResponseRecorder) (openapi.AuthSession, *http.Cookie) {
	t.Helper()
	assertStatus(t, res, http.StatusOK)
	var session openapi.AuthSession
	if err := json.Unmarshal(res.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	cookies := res.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected one session cookie")
	}
	cookie := cookies[0]
	if cookie.Name != "visaflow_session" || cookie.Path != apiPath || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatal("unexpected session cookie attributes")
	}
	if strings.Contains(res.Body.String(), cookie.Value) {
		t.Fatal("session token exposed in the response body")
	}
	return session, cookie
}

func assertProblem(t *testing.T, res *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	assertStatus(t, res, status)
	var problem openapi.Problem
	err := json.Unmarshal(res.Body.Bytes(), &problem)
	if err != nil || res.Header().Get("Content-Type") != "application/problem+json" ||
		problem.Code != code || problem.Title != http.StatusText(status) || problem.Status != status ||
		problem.Detail != nil || problem.RequestId == "" {
		t.Fatalf("unexpected problem response: %s", res.Body.String())
	}
}

func assertStatus(t *testing.T, res *httptest.ResponseRecorder, want int) {
	t.Helper()
	if res.Code != want {
		t.Fatalf("HTTP status = %d, want %d", res.Code, want)
	}
}
