package integration

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"
)

type Service struct {
	repo   Repository
	cipher Cipher
	auth   AuthClient
	now    func() time.Time
}

func NewService(repo Repository, cipher Cipher, auth AuthClient) *Service {
	return &Service{repo: repo, cipher: cipher, auth: auth, now: time.Now}
}

func (s *Service) View(ctx context.Context) (View, error) {
	c, err := s.repo.Current(ctx)
	if err != nil {
		return View{}, err
	}
	if c == nil {
		return View{}, nil
	}
	return View{Configured: true, EndpointID: c.EndpointID, Origin: c.Origin, Version: c.Version, HasKey: len(c.Key) > 0, Reconnect: c.Reconnect}, nil
}

func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("UUID entropy unavailable")
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func scope(c *Connection, field string) string { return c.EndpointID + ":" + field }
func clearTokens(c *Connection) {
	c.Access = nil
	c.Refresh = nil
	c.AccessExpires = time.Time{}
	c.RefreshExpires = time.Time{}
	c.Reconnect = true
}

// SaveSettings creates a new identity only when explicitly selected by the operator.
func (s *Service) SaveSettings(ctx context.Context, address, key string, newHIS bool, version int64) error {
	origin, err := ParseOrigin(address)
	if err != nil {
		return err
	}
	if len(key) > 8192 {
		return fmt.Errorf("API key превышает допустимую длину")
	}
	return s.repo.WithLock(ctx, func(session Session) error {
		c, err := session.Current(ctx)
		if err != nil {
			return err
		}
		if c != nil && c.Version != version {
			return ErrChanged
		}
		fresh := c == nil || newHIS
		nextVersion := int64(1)
		if c != nil {
			nextVersion = c.Version + 1
		}
		if fresh {
			if strings.TrimSpace(key) == "" {
				return fmt.Errorf("Для нового подключения нужен API key")
			}
			c = &Connection{ID: newID(), EndpointID: newID(), Version: nextVersion}
		} else {
			c.Version++
		}
		c.Origin = origin.String()
		if key != "" {
			c.Key, err = s.cipher.Seal(key, scope(c, "key"))
			if err != nil {
				return err
			}
		}
		if len(c.Key) == 0 {
			return fmt.Errorf("Введите API key")
		}
		clearTokens(c)
		return session.Save(ctx, c, fresh)
	})
}

func (s *Service) saveTokens(ctx context.Context, session Session, c *Connection, t Tokens) error {
	now := s.now()
	if t.Access == "" || t.Refresh == "" || !t.AccessExpires.After(now.Add(30*time.Second)) || !t.RefreshExpires.After(now) {
		return fmt.Errorf("HIS вернула некорректную пару токенов")
	}
	var err error
	c.Access, err = s.cipher.Seal(t.Access, scope(c, "access"))
	if err != nil {
		return err
	}
	c.Refresh, err = s.cipher.Seal(t.Refresh, scope(c, "refresh"))
	if err != nil {
		return err
	}
	c.AccessExpires = t.AccessExpires
	c.RefreshExpires = t.RefreshExpires
	c.Reconnect = false
	return session.Save(ctx, c, false)
}

// Connect is an explicit operator action; no background API-key fallback exists.
func (s *Service) Connect(ctx context.Context, version int64) error {
	return s.repo.WithLock(ctx, func(session Session) error {
		c, err := session.Current(ctx)
		if err != nil {
			return err
		}
		if c == nil {
			return ErrNotConfigured
		}
		if c.Version != version {
			return ErrChanged
		}
		origin, err := ParseOrigin(c.Origin)
		if err != nil {
			return err
		}
		key, err := s.cipher.Open(c.Key, scope(c, "key"))
		if err != nil {
			return err
		}
		clearTokens(c)
		if err = session.Save(ctx, c, false); err != nil {
			return err
		}
		tokens, err := s.auth.Token(ctx, origin, key)
		if err != nil {
			return err
		}
		if err = s.saveTokens(ctx, session, c, tokens); err != nil {
			return err
		}
		return s.auth.Probe(ctx, origin, tokens.Access)
	})
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	c, err := s.repo.Current(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if c == nil {
		return Snapshot{}, ErrNotConfigured
	}
	origin, err := ParseOrigin(c.Origin)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{EndpointID: c.EndpointID, Origin: origin, Version: c.Version}, nil
}

// Access checks an immutable operation snapshot before issuing any bearer.
func (s *Service) Access(ctx context.Context, snapshot Snapshot) (string, error) {
	var access string
	err := s.repo.WithLock(ctx, func(session Session) error {
		c, err := session.Current(ctx)
		if err != nil {
			return err
		}
		if c == nil {
			return ErrNotConfigured
		}
		if c.EndpointID != snapshot.EndpointID || c.Version != snapshot.Version || c.Origin != snapshot.Origin.String() {
			return ErrChanged
		}
		if c.Reconnect {
			return ErrReconnect
		}
		if c.AccessExpires.After(s.now().Add(30 * time.Second)) {
			access, err = s.cipher.Open(c.Access, scope(c, "access"))
			return err
		}
		if !c.RefreshExpires.After(s.now()) {
			clearTokens(c)
			if err = session.Save(ctx, c, false); err != nil {
				return err
			}
			return ErrReconnect
		}
		refresh, err := s.cipher.Open(c.Refresh, scope(c, "refresh"))
		if err != nil {
			return err
		}
		origin, err := ParseOrigin(c.Origin)
		if err != nil {
			return err
		}
		// This write commits BEFORE the one-time refresh HTTP request. A crash or
		// timeout can never cause that refresh to be replayed after restart.
		clearTokens(c)
		if err = session.Save(ctx, c, false); err != nil {
			return err
		}
		tokens, err := s.auth.Refresh(ctx, origin, refresh)
		if err != nil {
			return err
		}
		if err = s.saveTokens(ctx, session, c, tokens); err != nil {
			return err
		}
		access = tokens.Access
		return nil
	})
	return access, err
}
