package integration

import (
	"context"
	"errors"
	"time"
)

var ErrNotConfigured = errors.New("Подключение к HIS не настроено")
var ErrReconnect = errors.New("Нужно явно переподключиться к HIS")
var ErrChanged = errors.New("Настройки изменились. Обновите страницу")

type Connection struct {
	ID             string
	EndpointID     string
	Origin         string
	Name           string
	ConnectedOnce  bool
	Disconnected   bool
	Version        int64
	Key            []byte
	Access         []byte
	Refresh        []byte
	AccessExpires  time.Time
	RefreshExpires time.Time
	Reconnect      bool
}

type Snapshot struct {
	EndpointID string
	Origin     Origin
	Version    int64
}

type View struct {
	Name          string
	ConnectedOnce bool
	Disconnected  bool
	Configured    bool
	EndpointID    string
	Origin        string
	Version       int64
	HasKey        bool
	Reconnect     bool
}

type Session interface {
	Current(context.Context) (*Connection, error)
	Save(context.Context, *Connection, bool) error
}

type Repository interface {
	Current(context.Context) (*Connection, error)
	// WithLock holds a database session lock across committed writes and HTTP calls.
	WithLock(context.Context, func(Session) error) error
}

type Cipher interface {
	Seal(string, string) ([]byte, error)
	Open([]byte, string) (string, error)
}

type Tokens struct {
	Access         string    `json:"accessToken"`
	AccessExpires  time.Time `json:"accessTokenExpiresAt"`
	Refresh        string    `json:"refreshToken"`
	RefreshExpires time.Time `json:"refreshTokenExpiresAt"`
}

type AuthClient interface {
	Token(context.Context, Origin, string) (Tokens, error)
	Refresh(context.Context, Origin, string) (Tokens, error)
	Probe(context.Context, Origin, string) error
}

type Status struct {
	State     string    `json:"state"`
	CheckedAt time.Time `json:"checkedAt"`
}
