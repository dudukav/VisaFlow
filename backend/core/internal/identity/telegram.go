package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	initDataMaxAge  = 5 * time.Minute
	initDataSkew    = 30 * time.Second
	maxInitDataSize = 16 * 1024
	localInitData   = "visaflow-local-fixture"
	// Telegram user IDs have at most 52 significant bits.
	localTelegramID = 1 << 62
)

type TelegramVerifier struct {
	key          []byte
	localFixture bool
}

func NewTelegramVerifier(botToken string, localFixture bool) TelegramVerifier {
	verifier := TelegramVerifier{localFixture: localFixture}
	if botToken != "" {
		mac := hmac.New(sha256.New, []byte("WebAppData"))
		mac.Write([]byte(botToken))
		verifier.key = mac.Sum(nil)
	}
	return verifier
}

func (v TelegramVerifier) verify(initData string, now time.Time) (User, error) {
	if v.localFixture && initData == localInitData {
		return User{TelegramUserID: localTelegramID, TelegramDisplayName: "Тестовый заявитель"}, nil
	}
	if len(v.key) == 0 || initData == "" || len(initData) > maxInitDataSize {
		return User{}, ErrUnauthorized
	}

	fields, err := url.ParseQuery(initData)
	if err != nil {
		return User{}, ErrUnauthorized
	}
	if !v.validSignature(fields) {
		return User{}, ErrUnauthorized
	}

	timestamp, err := strconv.ParseInt(fields.Get("auth_date"), 10, 64)
	if err != nil || timestamp < now.Add(-initDataMaxAge).Unix() || timestamp > now.Add(initDataSkew).Unix() {
		return User{}, ErrUnauthorized
	}

	var user struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	}
	if err := json.Unmarshal([]byte(fields.Get("user")), &user); err != nil ||
		user.ID <= 0 || user.ID >= 1<<52 || strings.TrimSpace(user.FirstName) == "" {
		return User{}, ErrUnauthorized
	}

	return User{
		TelegramUserID:      user.ID,
		TelegramDisplayName: strings.TrimSpace(user.FirstName + " " + user.LastName),
	}, nil
}

func (v TelegramVerifier) validSignature(fields url.Values) bool {
	hash := fields["hash"]
	if len(hash) != 1 || len(hash[0]) != hex.EncodedLen(sha256.Size) {
		return false
	}
	expected, err := hex.DecodeString(hash[0])
	if err != nil {
		return false
	}

	keys := make([]string, 0, len(fields)-1)
	for key, values := range fields {
		if key == "" || len(values) != 1 ||
			strings.ContainsAny(key, "\r\n=") || strings.ContainsAny(values[0], "\r\n") {
			return false
		}
		if key != "hash" {
			keys = append(keys, key)
		}
	}
	// Sort field names before joining the HMAC data-check-string.
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, key+"="+fields.Get(key))
	}
	mac := hmac.New(sha256.New, v.key)
	mac.Write([]byte(strings.Join(lines, "\n")))
	return hmac.Equal(expected, mac.Sum(nil))
}
