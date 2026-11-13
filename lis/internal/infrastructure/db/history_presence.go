package db

import (
	"context"
	"errors"

	"laboratory-information-system/lis/internal/domain"
)

func (s *Store) Lookup(ctx context.Context, endpoint string, ids []string) (map[string]string, error) {
	if !domain.ValidID(endpoint) || len(ids) > 100 {
		return nil, errors.New("invalid history lookup")
	}
	for _, id := range ids {
		if !domain.ValidID(id) {
			return nil, errors.New("invalid history lookup")
		}
	}
	found := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return found, nil
	}
	rows, err := s.pool.Query(ctx, historyRowsSQL+`SELECT service_request_id::text,id::text FROM completed_analyses_history WHERE history_origin=(SELECT regexp_replace(his_origin, ':443$', '') FROM integration_connections WHERE his_endpoint_id=$1) AND service_request_id=ANY($2::uuid[])`, endpoint, ids)
	if err != nil {
		return nil, errors.New("history lookup unavailable")
	}
	defer rows.Close()
	for rows.Next() {
		var order, id string
		if err = rows.Scan(&order, &id); err != nil {
			return nil, errors.New("history lookup unavailable")
		}
		if existing, ok := found[order]; ok && existing != id {
			return nil, errors.New("conflicting history records")
		}
		found[order] = id
	}
	if rows.Err() != nil {
		return nil, errors.New("history lookup unavailable")
	}
	return found, nil
}
