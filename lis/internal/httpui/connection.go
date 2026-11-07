package httpui

import (
	"context"
	"net/http"
	"time"
)

func (h handler) registerConnection(mux *http.ServeMux) {
	mux.HandleFunc("GET /connection", func(w http.ResponseWriter, r *http.Request) {
		content := page{"Подключение к HIS", "Подключение к HIS не настроено", "Настройка адреса HIS и API key появится на следующем этапе. Секреты будут храниться только на сервере LIS."}
		if h.loadConnection(w, r, &content) {
			h.render(w, content)
		}
	})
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
		content.Detail = "Проверка соединения с HIS будет доступна на следующем этапе."
	}
	return true
}
