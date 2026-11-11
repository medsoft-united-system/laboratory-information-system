package httpui

import (
	"errors"
	"net/http"

	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

func (h handler) requestsError(w http.ResponseWriter, err error) {
	status, message := requestError(err)
	h.renderStatus(w, page{Title: "Назначения", Message: message, Detail: "Данные очереди не показаны. Обновите страницу после проверки подключения. Сохранённая локальная история доступна отдельно."}, status)
}
func requestError(err error) (int, string) {
	if errors.Is(err, integration.ErrNotConfigured) {
		return 200, "Подключение к HIS не настроено. Откройте настройки подключения"
	}
	if errors.Is(err, integration.ErrChanged) {
		return 409, "Настройки HIS изменились. Обновите очередь"
	}
	if errors.Is(err, requests.ErrInput) {
		return 400, "Некорректная или устаревшая ссылка. Обновите очередь"
	}
	if errors.Is(err, requests.ErrContract) {
		return 502, "Нарушение контракта HIS: данные заказа или результата не согласованы"
	}
	return readError(err)
}

func readError(err error) (int, string) {
	var read *requests.ReadError
	resource := "назначения"
	if errors.As(err, &read) {
		resource = read.Resource
	}
	var source *requests.SourceError
	if !errors.As(err, &source) {
		return 503, "Не удалось загрузить назначения. Проверьте подключение и повторите запрос"
	}
	if source.Kind == "credentials" {
		return 502, "Сервисная сессия HIS недоступна или настройки изменились. Проверьте подключение и обновите очередь"
	}
	switch source.Status {
	case 401:
		return 502, "HIS отклонила сервисную авторизацию (401). Проверьте подключение"
	case 403:
		return 502, "HIS запретила доступ сервисному аккаунту (403)"
	case 404:
		if resource == "назначение" {
			return 404, "Назначение не найдено в HIS"
		}
		return 502, "HIS не вернула сведения: " + resource + " (404)"
	}
	if source.Kind == "protocol" {
		return 502, "Нарушение контракта FHIR R5: HIS вернула некорректные данные"
	}
	if source.Kind == "transport" {
		if source.Code == "timeout" || source.Code == "canceled" {
			return 504, "HIS не ответила вовремя. Повторите загрузку вручную"
		}
		if source.Code == "tls_verification_failed" {
			return 502, "Сертификат HIS не прошёл проверку CA или имени сервера"
		}
		return 503, "HIS недоступна. Проверьте подключение и повторите загрузку вручную"
	}
	return 502, "Не удалось получить данные HIS: " + resource
}
