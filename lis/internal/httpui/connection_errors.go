package httpui

import (
	"errors"

	"laboratory-information-system/lis/internal/integration"
)

func connectionErrorMessage(err error) string {
	var formFailure connectionFormError
	if errors.As(err, &formFailure) {
		return formFailure.Error()
	}
	var known integration.ConnectionError
	if errors.As(err, &known) {
		return known.Error()
	}
	switch {
	case errors.Is(err, integration.ErrChanged):
		return "Настройки подключения изменились. Обновите страницу и повторите попытку."
	case errors.Is(err, integration.ErrNotConfigured):
		return "Сначала укажите адрес клиники и ключ доступа."
	case errors.Is(err, integration.ErrReconnect):
		return "Сервисная сессия завершена. Подключитесь к клинике снова."
	default:
		return integration.ConnectionError(0).Error()
	}
}

func connectionErrorField(err error) string {
	var known integration.ConnectionError
	if !errors.As(err, &known) {
		return ""
	}
	switch known {
	case integration.ErrInvalidOrigin, integration.ErrEndpoint, integration.ErrDNS:
		return "origin"
	case integration.ErrInvalidName:
		return "name"
	case integration.ErrKeyRequired, integration.ErrNewKeyRequired, integration.ErrKeyTooLong, integration.ErrKeyRejected, integration.ErrSavedCredentials:
		return "apiKey"
	default:
		return ""
	}
}
