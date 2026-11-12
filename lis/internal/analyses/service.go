// Package analyses confirms a single operator attempt and saves only results
// accepted by HIS. Attempts are short-lived memory, never a delivery queue.
package analyses

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"laboratory-information-system/lis/internal/domain"
	"laboratory-information-system/lis/internal/integration"
	"laboratory-information-system/lis/internal/requests"
)

type problem string

func (p problem) Error() string { return string(p) }

const ErrAttempt problem = "Форма устарела или уже отправлена. Проверьте результат в HIS перед новым вводом"
const ErrValue problem = "Введите результат: от 1 до 2000 символов"
const ErrCompleted problem = "Назначение уже выполнено. Откройте результат только для чтения"
const ErrOrderChanged problem = "Данные назначения изменились. Откройте форму заново"
const ErrHistory problem = "Результат сохранён в клинике, но не добавлен в историю. Восстановите историю."
const ErrUnknown problem = "Не удалось узнать, сохранён ли результат в клинике. Откройте анализ или восстановите историю."
const ErrNotFound problem = "Локальная запись не найдена"
const ErrBusy problem = "Слишком много открытых форм. Подождите и обновите страницу"

type Reader interface {
	Details(context.Context, string, *integration.Snapshot) (requests.Details, error)
}
type Writer interface {
	Create(context.Context, integration.Snapshot, requests.Order, string, time.Time) (requests.Result, error)
}
type Saver interface {
	Save(context.Context, requests.Details) (string, error)
}
type Record struct {
	ID, EndpointID         string
	ConnectionName, Origin string
	Details                requests.Details
	SavedAt                time.Time
}
type Archive interface {
	Get(context.Context, string) (Record, error)
	List(context.Context, HistoryQuery) (HistoryPage, error)
}
type Form struct {
	Attempt string
	Details requests.Details
}
type attempt struct {
	OrderID, PatientID, PractitionerID, LOINC string
	Snapshot                                  integration.Snapshot
	Expires                                   time.Time
	Used                                      bool
}
type Service struct {
	reader   Reader
	writer   Writer
	history  Saver
	mu       sync.Mutex
	attempts map[string]attempt
	now      func() time.Time
}

func NewService(reader Reader, writer Writer, history Saver) *Service {
	return &Service{reader: reader, writer: writer, history: history, attempts: make(map[string]attempt), now: time.Now}
}
func ValidValue(value string) bool {
	value = strings.TrimSpace(value)
	n := utf8.RuneCountInString(value)
	return utf8.ValidString(value) && n >= 1 && n <= 2000 && !strings.ContainsRune(value, 0)
}

func (s *Service) Open(ctx context.Context, id string, expected *integration.Snapshot) (Form, error) {
	details, err := s.reader.Details(ctx, id, expected)
	if err != nil {
		return Form{}, err
	}
	if details.Order.Status != "active" {
		return Form{Details: details}, ErrCompleted
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for key, value := range s.attempts {
		if !value.Expires.After(now) {
			delete(s.attempts, key)
		}
	}
	if len(s.attempts) >= 4096 {
		return Form{}, ErrBusy
	}
	token := rand.Text()
	s.attempts[token] = attempt{OrderID: details.Order.ID, PatientID: details.Order.PatientID, PractitionerID: details.Order.PractitionerID, LOINC: details.Order.LOINC, Snapshot: details.Snapshot, Expires: now.Add(15 * time.Minute)}
	return Form{Attempt: token, Details: details}, nil
}
func (s *Service) take(token, id string) (attempt, error) {
	return s.attemptFor(token, id, true)
}
func (s *Service) attemptFor(token, id string, consume bool) (attempt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.attempts[token]
	if !ok || !strings.EqualFold(value.OrderID, id) || value.Used || !value.Expires.After(s.now()) {
		return attempt{}, ErrAttempt
	}
	if consume {
		value.Used = true
		s.attempts[token] = value
	}
	return value, nil
}

// Retry reloads a still-open form without consuming or renewing its attempt.
func (s *Service) Retry(ctx context.Context, token, id string) (Form, error) {
	opened, err := s.attemptFor(token, id, false)
	if err != nil {
		return Form{}, err
	}
	details, err := s.current(ctx, opened)
	return Form{Attempt: token, Details: details}, err
}
func (s *Service) current(ctx context.Context, opened attempt) (requests.Details, error) {
	details, err := s.reader.Details(ctx, opened.OrderID, &opened.Snapshot)
	if err != nil {
		return requests.Details{}, err
	}
	if details.Order.Status != "active" {
		return details, ErrCompleted
	}
	if !strings.EqualFold(details.Order.PatientID, opened.PatientID) || !strings.EqualFold(details.Order.PractitionerID, opened.PractitionerID) || details.Order.LOINC != opened.LOINC {
		return requests.Details{}, ErrOrderChanged
	}
	return details, nil
}
func (s *Service) Perform(ctx context.Context, token, id, value string) (string, error) {
	if !ValidValue(value) {
		return "", ErrValue
	}
	value = strings.TrimSpace(value)
	opened, err := s.take(token, id)
	if err != nil {
		return "", err
	}
	details, err := s.current(ctx, opened)
	if err != nil {
		return "", err
	}
	issued := s.now().UTC().Truncate(time.Millisecond)
	result, err := s.writer.Create(ctx, details.Snapshot, details.Order, value, issued)
	if err != nil {
		return "", err
	}
	if !domain.ValidID(result.ID) || strings.EqualFold(result.ID, details.Order.ID) || !strings.EqualFold(result.OrderID, details.Order.ID) || !strings.EqualFold(result.PatientID, details.Order.PatientID) || result.LOINC != details.Order.LOINC || result.Value != value || !result.IssuedAt.Equal(issued) {
		return "", ErrUnknown
	}
	details.Result = &result
	localID, err := s.history.Save(ctx, details)
	if err != nil || !domain.ValidID(localID) {
		return "", ErrHistory
	}
	return localID, nil
}
func Unknown(err error) bool {
	var source *requests.SourceError
	return errors.Is(err, ErrUnknown) || (errors.As(err, &source) && source.UnknownOutcome)
}

// AttemptContext is read-only metadata used to pin a manual GET-check link even
// after a failed/consumed attempt. It contains no entered result or patient name.
func (s *Service) AttemptContext(token, id string) (integration.Snapshot, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.attempts[token]
	if !ok || !strings.EqualFold(a.OrderID, id) {
		return integration.Snapshot{}, "", false
	}
	return a.Snapshot, a.OrderID, true
}
