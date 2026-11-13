package httpui

import (
	"crypto/subtle"
	"net/http"
	"strconv"
)

type connectionFormError uint8

const (
	errInvalidConnectionForm connectionFormError = iota + 1
	errUnverifiedConnectionForm
	errInvalidConnectionVersion
	errInvalidConnectionChoice
)

func (e connectionFormError) Error() string {
	switch e {
	case errUnverifiedConnectionForm:
		return "Не удалось подтвердить форму. Обновите страницу и повторите подключение."
	case errInvalidConnectionVersion:
		return "Форма подключения устарела или повреждена. Обновите страницу и повторите попытку."
	case errInvalidConnectionChoice:
		return "Выберите, к какой клинике подключиться."
	default:
		return "Не удалось прочитать форму. Обновите страницу и заполните её заново."
	}
}

func (e connectionFormError) status() int {
	if e == errUnverifiedConnectionForm {
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}

func readConnectionForm(w http.ResponseWriter, r *http.Request) (int64, connectionFormError) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		return 0, errInvalidConnectionForm
	}
	cookie, err := r.Cookie("lis_csrf")
	if err != nil || len(cookie.Value) != 64 || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(r.PostForm.Get("csrf"))) != 1 {
		return 0, errUnverifiedConnectionForm
	}
	version, err := strconv.ParseInt(r.PostForm.Get("version"), 10, 64)
	if err != nil || version < 0 {
		return 0, errInvalidConnectionVersion
	}
	return version, 0
}

// Other workflows keep the same validation and status codes.
func parseConnectionForm(w http.ResponseWriter, r *http.Request) (int64, bool) {
	version, failure := readConnectionForm(w, r)
	if failure != 0 {
		http.Error(w, failure.Error(), failure.status())
		return 0, false
	}
	return version, true
}

func (h handler) connectionVersion(w http.ResponseWriter, r *http.Request) (int64, bool) {
	version, failure := readConnectionForm(w, r)
	if failure != 0 {
		h.connectionError(w, r, failure)
		return 0, false
	}
	return version, true
}
