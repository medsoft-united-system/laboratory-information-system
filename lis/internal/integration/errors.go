package integration

// ConnectionError is a closed set of safe explanations. It never contains
// a response body, credential, URL or underlying infrastructure diagnostic.
type ConnectionError uint8

const (
	ErrInvalidOrigin ConnectionError = iota + 1
	ErrInvalidName
	ErrKeyRequired
	ErrNewKeyRequired
	ErrKeyTooLong
	ErrKeyRejected
	ErrSessionRejected
	ErrAccessDenied
	ErrDNS
	ErrUnavailable
	ErrTimeout
	ErrCancelled
	ErrCertificate
	ErrEndpoint
	ErrRedirect
	ErrRateLimited
	ErrRemoteFailure
	ErrProtocol
	ErrIncompatible
	ErrInvalidSession
	ErrSavedCredentials
	ErrSettingsUnavailable
	ErrDisconnectRequired
)

func (e ConnectionError) Error() string {
	switch e {
	case ErrInvalidOrigin:
		return "Введите полный HTTPS-адрес API клиники. Допускается адрес сервера или путь /fhir."
	case ErrInvalidName:
		return "Название клиники должно быть не длиннее 80 символов и не содержать переносов строк."
	case ErrKeyRequired:
		return "Введите ключ доступа к клинике."
	case ErrNewKeyRequired:
		return "Введите новый ключ доступа."
	case ErrKeyTooLong:
		return "Ключ доступа слишком длинный. Скопируйте только ключ, выданный в HIS."
	case ErrKeyRejected:
		return "Клиника отклонила ключ доступа. Проверьте ключ и активность сервисного аккаунта в HIS."
	case ErrSessionRejected:
		return "Клиника отклонила сервисную сессию. Повторите подключение; если ошибка повторится, обратитесь к администратору HIS."
	case ErrAccessDenied:
		return "Сервисному аккаунту запрещён доступ. Попросите администратора HIS проверить его права."
	case ErrDNS:
		return "Не удалось найти сервер клиники. Проверьте имя сервера в адресе и доступность сети."
	case ErrUnavailable:
		return "Не удалось связаться с HIS. Проверьте, что сервер клиники запущен и доступен из LIS."
	case ErrTimeout:
		return "HIS не ответила вовремя. Проверьте связь и повторите подключение."
	case ErrCancelled:
		return "Запрос подключения отменён. Повторите попытку."
	case ErrCertificate:
		return "Сертификат HIS не прошёл проверку. Попросите администратора проверить сертификат клиники и доверие к нему в LIS."
	case ErrEndpoint:
		return "По этому адресу не найден API HIS. Проверьте адрес и порт сервера клиники."
	case ErrRedirect:
		return "HIS перенаправляет запрос на другой адрес. Укажите конечный HTTPS-адрес API клиники."
	case ErrRateLimited:
		return "Слишком много попыток подключения. Подождите немного и попробуйте снова."
	case ErrRemoteFailure:
		return "На стороне HIS произошла ошибка. Повторите попытку позже или обратитесь к её администратору."
	case ErrProtocol:
		return "Клиника вернула некорректный ответ. Проверьте адрес API и совместимость HIS с LIS."
	case ErrIncompatible:
		return "HIS не подтвердила совместимость с LIS. Попросите администратора проверить поддержку FHIR R5."
	case ErrInvalidSession:
		return "HIS выдала некорректную или уже истекшую сессию. Попросите администратора проверить настройки и время на серверах HIS и LIS."
	case ErrSavedCredentials:
		return "Не удалось прочитать сохранённый ключ доступа. Выберите замену ключа и введите его заново."
	case ErrSettingsUnavailable:
		return "Не удалось загрузить или сохранить настройки подключения. Попробуйте ещё раз."
	case ErrDisconnectRequired:
		return "Сначала отключите текущую клинику, затем выберите другую."
	default:
		return "Не удалось подключиться. Повторите попытку; если ошибка повторится, обратитесь к администратору."
	}
}
