package integrations

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type ClientCredentials struct{ ID, Secret string }

func (s *Store) SetClients(trakt, simkl ClientCredentials) {
	s.clients = map[string]ClientCredentials{ProviderTrakt: trakt, ProviderSimkl: simkl}
}

// Never mix a legacy client ID with the server application's secret.
func (s *Store) resolve(c *IntegrationConfig) {
	if c.APIKey != "" {
		return
	}
	client := s.clients[c.Provider]
	if client.ID != "" {
		c.APIKey, c.APISecret, c.server = client.ID, client.Secret, true
	}
}

func (c IntegrationConfig) refreshWindow() time.Duration {
	if c.Lifetime <= 0 {
		return 24 * time.Hour
	}
	return min(24*time.Hour, time.Duration(c.Lifetime)*time.Second/4)
}

// Account writes must not race a pull or push that can repopulate cleared
// sync state. The refresh locker still serializes rotating token exchanges.

func (s *Store) appLock(u int, p string) *sync.RWMutex {
	if s == nil || s.appLocks == nil {
		return new(sync.RWMutex)
	}
	lock, _ := s.appLocks.LoadOrStore(tokenLockKey{userID: u, provider: p}, new(sync.RWMutex))
	return lock.(*sync.RWMutex)
}

type credentialAction int

const (
	saveFields credentialAction = iota
	saveApp
	forgetApp
	disconnect
)

func (s *Store) SaveApplication(ctx context.Context, u int, p string, in IntegrationSaveInput) (IntegrationStatus, error) {
	lock := s.appLock(u, p)
	lock.Lock()
	defer lock.Unlock()
	return s.save(ctx, u, p, in, saveApp)
}

func (s *Store) RemoveCredentials(ctx context.Context, u int, p string) (IntegrationStatus, error) {
	if p != ProviderTrakt && p != ProviderSimkl {
		return EmptyStatus(p), ErrInvalidProvider
	}
	lock := s.appLock(u, p)
	lock.Lock()
	defer lock.Unlock()
	return s.save(ctx, u, p, IntegrationSaveInput{}, forgetApp)
}

// Apply only user-supplied values to the stored row. Resolved server
// credentials are never copied to SQLite, including on partial updates.
func (c *IntegrationConfig) applyClient(in IntegrationSaveInput, action credentialAction) (bool, error) {
	key, secret := strings.TrimSpace(in.APIKey), strings.TrimSpace(in.APISecret)
	old := c.APIKey
	if action == forgetApp {
		c.APIKey, c.APISecret = "", ""
	} else {
		if key != "" && key != old {
			c.APIKey = key
			if c.Provider != ProviderMDBList {
				c.APISecret = ""
			}
		}
		if secret != "" {
			c.APISecret = secret
		}
	}
	if action == saveApp && c.Provider != ProviderMDBList {
		if c.APIKey == "" {
			return false, fmt.Errorf("%w: Uygulama için Client ID gerekli", ErrInvalidInput)
		}
		if c.Provider == ProviderSimkl && c.APISecret == "" {
			return false, fmt.Errorf("%w: SIMKL için Client ID ve Client Secret birlikte gerekli", ErrInvalidInput)
		}
	}
	return c.Provider != ProviderMDBList && old != c.APIKey, nil
}
