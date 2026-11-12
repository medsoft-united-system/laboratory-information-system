package analyses

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"laboratory-information-system/lis/internal/domain"
)

type HistoryQuery struct {
	Search   string
	Limit    int
	Before   time.Time
	BeforeID string
}

func (q HistoryQuery) Valid() bool {
	return q.Limit >= 1 && q.Limit <= 100 && utf8.ValidString(q.Search) && utf8.RuneCountInString(q.Search) <= 200 && !strings.ContainsRune(q.Search, 0) && ((q.Before.IsZero() && q.BeforeID == "") || (!q.Before.IsZero() && domain.ValidID(q.BeforeID)))
}

type HistoryPage struct {
	Records []Record
	More    bool
}

// HistoryLookup reads local record IDs for an HIS page without writing history.
type HistoryLookup interface {
	Lookup(context.Context, string, []string) (map[string]string, error)
}
