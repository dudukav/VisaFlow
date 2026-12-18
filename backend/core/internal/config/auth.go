package config

import (
	"errors"
	"net"
	"os"
	"strconv"
)

type AuthConfig struct {
	TelegramBotToken string
	LocalFixture     bool
}

func loadAuthConfig(serverAddress string) (AuthConfig, error) {
	fixture, err := strconv.ParseBool(getEnv("AUTH_DEV_FIXTURE", "false"))
	if err != nil {
		return AuthConfig{}, errors.New("AUTH_DEV_FIXTURE must be a boolean")
	}
	if fixture {
		if os.Getenv("APP_ENV") != "local" {
			return AuthConfig{}, errors.New("AUTH_DEV_FIXTURE requires APP_ENV=local")
		}
		host, _, err := net.SplitHostPort(serverAddress)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return AuthConfig{}, errors.New("AUTH_DEV_FIXTURE requires a loopback SERVER_ADDRESS")
		}
	}

	return AuthConfig{
		TelegramBotToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
		LocalFixture:     fixture,
	}, nil
}
