package identity

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTelegramInitData(t *testing.T) {
	// A fixed signature computed outside the verifier for a synthetic payload.
	const signed = "auth_date=1793491200&user=%7B%22id%22%3A100003%2C%22first_name%22%3A%22%D0%A2%D0%B5%D1%81%D1%82%22%2C%22last_name%22%3A%22%D0%9F%D0%BB%D1%8E%D1%81+%2B%22%7D" +
		"&signature=signed-by-telegram&query_id=local-test&hash=cc73f9b54f709f8942bcbe6538d5d4cadada46928f1431bb22cf5fbfa7c5b269"
	start := time.Unix(1793491200, 0)
	const botToken = "local-telegram-test-token"

	tests := []struct {
		name     string
		input    string
		botToken string
		offset   time.Duration
		valid    bool
	}{
		{name: "signed data", input: signed, botToken: botToken, valid: true},
		{name: "maximum age", input: signed, botToken: botToken, offset: initDataMaxAge, valid: true},
		{name: "clock difference", input: signed, botToken: botToken, offset: -initDataSkew, valid: true},
		{name: "expired", input: signed, botToken: botToken, offset: initDataMaxAge + time.Second},
		{name: "future date", input: signed, botToken: botToken, offset: -initDataSkew - time.Second},
		{name: "wrong bot", input: signed, botToken: "another-test-bot"},
		{name: "no configured token", input: signed},
		{name: "changed user", input: strings.Replace(signed, "100003", "100004", 1), botToken: botToken},
		{name: "duplicate parameter", input: signed + "&auth_date=1793491200", botToken: botToken},
		{name: "invalid URL escaping", input: signed + "&start_param=%XX", botToken: botToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user, err := NewTelegramVerifier(tt.botToken, false).verify(tt.input, start.Add(tt.offset))
			if !tt.valid {
				if !errors.Is(err, ErrUnauthorized) {
					t.Fatalf("verification error = %v, want unauthorized", err)
				}
				return
			}
			if err != nil || user.TelegramUserID != 100003 || user.TelegramDisplayName != "Тест Плюс +" {
				t.Fatalf("verify signed fixture: user = %+v, error = %v", user, err)
			}
		})
	}
}
