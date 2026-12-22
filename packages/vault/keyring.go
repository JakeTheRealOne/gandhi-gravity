package vault

import (
	"errors"

	"github.com/zalando/go-keyring"
)

const (
	keyringService = "org.gandhi-gravity.vault"
	keyringUser    = "vault-wrap-key"
)

var errKeyringNotFound = errors.New("vault: keyring entry not found")

// Keyring abstracts the OS native keyring so tests can inject a fake backend.
type Keyring interface {
	Get(service, user string) (string, error)
	Set(service, user, secret string) error
	Delete(service, user string) error
}

type osKeyring struct{}

func (osKeyring) Get(service, user string) (string, error) {
	s, err := keyring.Get(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", errKeyringNotFound
	}
	return s, err
}

func (osKeyring) Set(service, user, secret string) error {
	return keyring.Set(service, user, secret)
}

func (osKeyring) Delete(service, user string) error {
	err := keyring.Delete(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return errKeyringNotFound
	}
	return err
}
