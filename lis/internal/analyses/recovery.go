package analyses

import (
	"context"
	"errors"

	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

const ErrNoResult problem = "Результат в HIS не найден. Исход прежней отправки не подтверждён; повторная отправка не выполнена"
const ErrRestore problem = "Результат прочитан из HIS, но история LIS не сохранена. Можно повторить восстановление через GET"
const ErrHistoryConflict problem = "Локальная история содержит другой результат этого назначения. Данные не изменены"

type RecoveryReader interface {
	RecoveryDetails(context.Context, string, *integration.Snapshot) (requests.Details, error)
}
type Restorer interface {
	Restore(context.Context, requests.Details) (string, error)
}

// Recovery has no medical writer: the remote side is read-only by construction.
type Recovery struct {
	reader RecoveryReader
	store  Restorer
}

func NewRecovery(reader RecoveryReader, store Restorer) *Recovery {
	return &Recovery{reader: reader, store: store}
}
func (s *Recovery) Restore(ctx context.Context, id string, expected *integration.Snapshot) (string, error) {
	if expected == nil {
		return "", requests.ErrInput
	}
	details, err := s.reader.RecoveryDetails(ctx, id, expected)
	if err != nil {
		return "", err
	}
	if details.Result == nil {
		return "", ErrNoResult
	}
	localID, err := s.store.Restore(ctx, details)
	if errors.Is(err, ErrHistoryConflict) {
		return "", err
	}
	if err != nil {
		return "", ErrRestore
	}
	return localID, nil
}
