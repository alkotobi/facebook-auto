package keychain

import (
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

const (
	Service       = "facebook-auto"
	AccountPageID = "page-id"
	AccountToken  = "page-token"
)

type Error struct {
	Account string
	Err     error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return "credential store unavailable for " + e.Account
	}
	return fmt.Sprintf("credential store unavailable for %s: %v", e.Account, e.Err)
}
func (e *Error) Unwrap() error { return e.Err }

func get(account string) (string, error) {
	v, err := keyring.Get(Service, account)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return "", nil
		}
		return "", &Error{Account: account, Err: err}
	}
	return v, nil
}

func set(account, value string) error {
	if err := keyring.Set(Service, account, value); err != nil {
		return &Error{Account: account, Err: err}
	}
	return nil
}

func GetPageID() (string, error)    { return get(AccountPageID) }
func GetPageToken() (string, error) { return get(AccountToken) }
func SetPageID(v string) error      { return set(AccountPageID, v) }
func SetPageToken(v string) error   { return set(AccountToken, v) }

func MaskToken(t string) string {
	if len(t) <= 12 {
		if t == "" {
			return ""
		}
		return "***"
	}
	return t[:6] + "..." + t[len(t)-4:]
}
