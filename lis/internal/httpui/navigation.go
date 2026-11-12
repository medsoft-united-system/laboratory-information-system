package httpui

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"laboratory-information-system/lis/internal/domain"
	"laboratory-information-system/lis/internal/integration"
)

// Tokens contain navigation metadata only, never patient data or credentials.
// The existing external master key makes tokens portable across replicas/restarts;
// a separate AEAD scope prevents reuse of encrypted credentials as navigation.
type navigation struct {
	cipher integration.Cipher
	now    func() time.Time
}
type navigationState struct {
	Kind       string `json:"kind"`
	EndpointID string `json:"endpoint"`
	Origin     string `json:"origin"`
	Version    int64  `json:"version"`
	Status     string `json:"status,omitempty"`
	Count      int    `json:"count,omitempty"`
	Next       string `json:"next,omitempty"`
	OrderID    string `json:"order,omitempty"`
	Expires    int64  `json:"expires"`
}

func (n navigation) encode(state navigationState) (string, error) {
	if n.cipher == nil {
		return "", errors.New("navigation cipher unavailable")
	}
	state.Expires = n.now().Add(15 * time.Minute).Unix()
	raw, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	encrypted, err := n.cipher.Seal(string(raw), "lis-ui-navigation:v1")
	if err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(encrypted)
	if len(token) > 16<<10 {
		return "", errors.New("navigation token too large")
	}
	return token, nil
}
func (n navigation) decode(token, kind string) (navigationState, error) {
	invalid := errors.New("Ссылка устарела или повреждена. Обновите очередь")
	if n.cipher == nil || len(token) > 16<<10 {
		return navigationState{}, invalid
	}
	encrypted, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return navigationState{}, invalid
	}
	raw, err := n.cipher.Open(encrypted, "lis-ui-navigation:v1")
	if err != nil {
		return navigationState{}, invalid
	}
	var state navigationState
	if json.Unmarshal([]byte(raw), &state) != nil || state.Kind != kind || state.Expires <= n.now().Unix() || !domain.ValidID(state.EndpointID) || state.Version < 1 {
		return navigationState{}, invalid
	}
	if _, err = state.snapshot(); err != nil {
		return navigationState{}, invalid
	}
	if kind == "page" && (state.Status != "active" && state.Status != "completed" || state.Count < 1 || state.Count > 100 || len(state.Next) > 8192) {
		return navigationState{}, invalid
	}
	if kind == "detail" && !domain.ValidID(state.OrderID) {
		return navigationState{}, invalid
	}
	return state, nil
}
func (s navigationState) snapshot() (integration.Snapshot, error) {
	origin, err := integration.ParseOrigin(s.Origin)
	if err != nil || origin.String() != s.Origin {
		return integration.Snapshot{}, errors.New("invalid navigation origin")
	}
	return integration.Snapshot{EndpointID: s.EndpointID, Version: s.Version, Origin: origin}, nil
}
func stateFor(snapshot integration.Snapshot, kind string) navigationState {
	return navigationState{Kind: kind, EndpointID: snapshot.EndpointID, Version: snapshot.Version, Origin: snapshot.Origin.String()}
}

func (h handler) detailsURL(id string, snapshot integration.Snapshot) (string, error) {
	state := stateFor(snapshot, "detail")
	state.OrderID = id
	token, err := h.navigation.encode(state)
	if err != nil {
		return "", err
	}
	return "/requests/" + id + "?" + url.Values{"state": {token}}.Encode(), nil
}
