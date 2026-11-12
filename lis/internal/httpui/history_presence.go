package httpui

import (
	"context"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/integration"
)

type localHistoryView struct{ Message, LocalURL, RestoreURL string }

func (h handler) localHistory(parent context.Context, snapshot integration.Snapshot, ids []string) map[string]localHistoryView {
	states := make(map[string]localHistoryView, len(ids))
	if len(ids) == 0 {
		return states
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	var saved map[string]string
	available := false
	if h.historyLookup != nil {
		var err error
		saved, err = h.historyLookup.Lookup(ctx, snapshot.EndpointID, ids)
		available = err == nil
	}
	for _, id := range ids {
		state := localHistoryView{Message: "Не удалось проверить историю LIS"}
		if available {
			if localID, ok := saved[strings.ToLower(id)]; ok {
				state.Message = "В истории LIS"
				state.LocalURL = "/history/" + localID
			} else {
				state.Message = "Нет в истории LIS — требуется восстановление"
				state.RestoreURL = h.recoveryURL(id, snapshot)
			}
		}
		states[id] = state
	}
	return states
}
