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
	rows, err := s.pool.Query(ctx, `SELECT service_request_id::text,id::text FROM completed_analyses WHERE his_endpoint_id=$1 AND service_request_id=ANY($2::uuid[])`, endpoint, ids)
	if err != nil {
		return nil, errors.New("history lookup unavailable")
	}
	defer rows.Close()
	for rows.Next() {
		var order, id string
		if err = rows.Scan(&order, &id); err != nil {
			return nil, errors.New("history lookup unavailable")
		}
		found[order] = id
	}
	if rows.Err() != nil {
		return nil, errors.New("history lookup unavailable")
	}
	return found, nil
}
