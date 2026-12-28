// Package secret keeps the Replicant Space API token in the OS keyring.
package secret

import (
	"errors"
	"strings"

	"github.com/zalando/go-keyring"
)

const (
	service = "bobiverse"
	user    = "replicant-space-api-token"
)

// ErrNotFound means no token is stored yet.
var ErrNotFound = errors.New("no api token stored")

func Save(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("api token is empty")
	}
	return keyring.Set(service, user, token)
}

func Load() (string, error) {
	t, err := keyring.Get(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	return t, err
}

func Delete() error {
	err := keyring.Delete(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// Mask shows only the last four characters, so the token never reaches the screen.
func Mask(token string) string {
	if len(token) <= 4 {
		return "••••"
	}
	return "••••••••" + token[len(token)-4:]
}
