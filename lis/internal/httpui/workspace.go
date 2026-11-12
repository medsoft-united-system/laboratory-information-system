package httpui

import (
	"context"
	"net/http"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/integration"
)

func (h handler) historyAllowed(ctx context.Context, view integration.View) bool {
	if view.ConnectedOnce {
		return true
	}
	if h.store != nil {
		count, err := h.store.CompletedCount(ctx)
		return err == nil && count > 0
	}
	return false
}
func (h handler) requireConnection(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		work := r.URL.Path == "/requests" || strings.HasPrefix(r.URL.Path, "/requests/")
		history := r.URL.Path == "/history" || strings.HasPrefix(r.URL.Path, "/history/")
		if h.integration != nil && (work || history) {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			view, err := h.integration.View(ctx)
			if err != nil {
				http.Error(w, "Не удалось открыть подключение", 503)
				return
			}
			allowed := view.ConnectedOnce && !view.Disconnected
			if history {
				allowed = h.historyAllowed(ctx, view)
			}
			if !allowed {
				http.Redirect(w, r, "/connection", http.StatusSeeOther)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
