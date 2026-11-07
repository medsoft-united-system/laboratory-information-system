package httpui

import (
	"context"
	"net/http"
	"time"
)

func (h handler) registerHistory(mux *http.ServeMux) {
	mux.HandleFunc("GET /history", h.history)
}

func (h handler) history(w http.ResponseWriter, r *http.Request) {
	content := page{Title: "История анализов", Message: "История пока пуста", Detail: "Хранилище истории ещё не подключено. После его подключения здесь будут доступны завершённые анализы, в том числе при выключенной HIS."}
	if h.store != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		count, err := h.store.CompletedCount(ctx)
		if err != nil {
			http.Error(w, "Хранилище истории недоступно", http.StatusServiceUnavailable)
			return
		}
		content.Detail = "История хранится в собственной PostgreSQL LIS. Просмотр результатов будет добавлен на этапе проведения анализов."
		if count > 0 {
			content.Message = "В истории есть завершённые анализы"
		}
	}
	h.render(w, content)
}
