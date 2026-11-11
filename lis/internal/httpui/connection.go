package httpui

import (
	"context"
	"net/http"
	"time"
)

func (h handler) registerConnection(mux *http.ServeMux) {
	mux.HandleFunc("GET /connection", func(w http.ResponseWriter, r *http.Request) { h.connectionPage(w, r, "") })
	if h.integration != nil {
		mux.HandleFunc("POST /connection", h.saveConnection)
		mux.HandleFunc("POST /connection/check", h.checkConnection)
	}

}

// loadConnection shares only the local configuration lookup with the queue page.
func (h handler) loadConnection(w http.ResponseWriter, r *http.Request, content *page) bool {
	if h.store == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	exists, err := h.store.HasConnection(ctx)
	if err != nil {
		http.Error(w, "Хранилище настроек недоступно", http.StatusServiceUnavailable)
		return false
	}
	if exists {
		content.Message = "Настройки подключения сохранены"
		content.Detail = "Проверить связь можно на странице подключения. Загрузка назначений появится на следующем этапе."
	}
	return true
}
