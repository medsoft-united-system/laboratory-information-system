package fhir

import "fmt"

type Error struct {
	Kind       string
	HTTPStatus int
	Code       string
	FHIRCode   string
	// UnknownOutcome means a POST may have been committed by HIS. Never retry it
	// automatically, regardless of this flag; use an explicit GET to verify it.
	UnknownOutcome bool
}

func (e *Error) Error() string {
	if e.UnknownOutcome {
		return "Не удалось подтвердить исход отправки в HIS. Проверьте состояние через GET"
	}
	if e.HTTPStatus != 0 {
		if e.Kind == "http" {
			return fmt.Sprintf("HIS отклонила запрос: HTTP %d (%s)", e.HTTPStatus, e.Code)
		}
		return fmt.Sprintf("Некорректный ответ HIS: HTTP %d (%s)", e.HTTPStatus, e.Code)
	}
	switch e.Kind {
	case "credentials":
		return "Не удалось получить сервисный доступ. Проверьте подключение и версию настроек"
	case "transport":
		return "Ошибка соединения с HIS (" + e.Code + ")"
	case "input":
		return "Данные запроса не соответствуют согласованному FHIR R5 C2"
	default:
		return "Ответ HIS не соответствует согласованному FHIR R5 C2"
	}
}
func invalid() error  { return &Error{Kind: "protocol", Code: "invalid_resource"} }
func badInput() error { return &Error{Kind: "input", Code: "invalid_input"} }
