// Package httpui renders the operator interface. It does not call HIS directly.
package httpui

import (
	"context"
	"embed"
	"html/template"
	"net/http"
	"time"
)

//go:embed page.html
var templates embed.FS

var pageTemplate = template.Must(template.ParseFS(templates, "page.html"))

type page struct {
	Title   string
	Message string
	Detail  string
}

// Storage supplies local data; no operation depends on HIS availability.
type Storage interface {
	Ping(context.Context) error
	HasConnection(context.Context) (bool, error)
	CompletedCount(context.Context) (int, error)
}

// NewHandler creates an interface that can start without a configured HIS.
func NewHandler(store Storage) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if store == nil || store.Ping(ctx) != nil {
			http.Error(w, "LIS database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/connection", http.StatusSeeOther)
	})
	pages := map[string]page{
		"/connection": {"Подключение к HIS", "Подключение к HIS не настроено", "Настройка адреса HIS и API key появится на следующем этапе. Секреты будут храниться только на сервере LIS."},
		"/requests":   {"Назначения", "Подключение к HIS не настроено", "После настройки подключения здесь можно будет вручную загрузить назначения из HIS."},
		"/history":    {"История анализов", "История пока пуста", "Хранилище истории ещё не подключено. После его подключения здесь будут доступны завершённые анализы, в том числе при выключенной HIS."},
	}
	for path, initial := range pages {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			content := initial
			if store != nil {
				ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
				defer cancel()
				switch path {
				case "/connection", "/requests":
					exists, err := store.HasConnection(ctx)
					if err != nil {
						http.Error(w, "Хранилище настроек недоступно", http.StatusServiceUnavailable)
						return
					}
					if exists {
						content.Message = "Настройки подключения сохранены"
						content.Detail = "Проверка соединения с HIS будет доступна на следующем этапе."
					}
				case "/history":
					count, err := store.CompletedCount(ctx)
					if err != nil {
						http.Error(w, "Хранилище истории недоступно", http.StatusServiceUnavailable)
						return
					}
					content.Detail = "История хранится в собственной PostgreSQL LIS. Просмотр результатов будет добавлен на этапе проведения анализов."
					if count > 0 {
						content.Message = "В истории есть завершённые анализы"
					}
				}
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
			if err := pageTemplate.Execute(w, content); err != nil {
				return
			}
		})
	}
	return mux
}
