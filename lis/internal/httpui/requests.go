package httpui

import "net/http"

func (h handler) registerRequests(mux *http.ServeMux) {
	mux.HandleFunc("GET /requests", func(w http.ResponseWriter, r *http.Request) {
		content := page{"Назначения", "Подключение к HIS не настроено", "После настройки подключения здесь можно будет вручную загрузить назначения из HIS."}
		if h.loadConnection(w, r, &content) {
			h.render(w, content)
		}
	})
}
