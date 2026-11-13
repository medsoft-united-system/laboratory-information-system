# Проверки Go LIS — T7

Тесты используют согласованные [fixtures C2](../tests/Fixtures/Lab3/README.md), локальную HTTPS HIS и отдельную PostgreSQL. Запущенная .NET HIS, её credentials и закрытые ключи не нужны. Общие JSON-примеры не менялись.

## Запуск

```sh
# Быстрый автономный набор: PostgreSQL/binary tests явно пропускаются без DSN.
make lis-test

# Полный набор: обязательна отдельная тестовая PostgreSQL с правом CREATE SCHEMA.
export LIS_TEST_DB_DSN='postgres://USER:PASSWORD@127.0.0.1:5432/lis_test?sslmode=disable'
make lis-test-integration
```

Команды выполняют `go test -race -count=1 -timeout 120s ./...`, `go vet ./...`, `go build ./...` и Python unittest-проверки. Для JS-регрессии нужен Node.js: CI проверяет его наличие, локально без Node этот тест явно пропускается. Полная команда останавливается с ошибкой, если DSN отсутствует. DSN не печатается; используйте тестовые credentials. Каждый DB-тест создаёт свою схему и удаляет её. Бинарные тесты дополнительно проверяют, что сервер применил миграции именно в своей схеме до сохранения настроек.

`lis/tests` собирает настоящий Go LIS с `-race`, запускает процесс на динамическом loopback-порту, передаёт временный master key и публичный сертификат HTTPS fixture. Окружение `LIS_*` родителя заменяется тестовыми настройками. После завершения процесс останавливается, схемы и временные файлы очищаются. Refresh helper — специальный тест, который обычно пропускается; родитель запускает его дважды в отдельных OS-процессах. Это ожидаемый skip и при полном прогоне.

## Соответствие требованиям

Журнал FHIR проверяется отдельно: `internal/fhirlog/journal_test.go` покрывает включение/остановку, лимиты, очистку при незавершённом запросе, конкурентную запись и скрытие секретов. `fhir/journal_test.go` выполняет настоящие HTTPS GET/POST, проверяет `201`, ошибку `500`, timeout и отсутствие повторов. `hisauth/TestTechnicalContractAndProbe` подтверждает, что из token/refresh/testConnection/metadata сохраняется только FHIR metadata. `httpui/fhir_journal_test.go` проверяет раскрываемые данные, HTML-экранирование и CSRF для управления журналом. Настройка записи при старте проверяется в `cmd/lis/config_test.go`.

`make integration-smoke HIS_DIR=/path/to/hospital-information-system` дополнительно открывает журнал настоящего Go LIS после создания результата в одноразовой .NET HIS. Проверяет реальные GET/POST, JSON Observation, значение, серверный ID и HTTP 201, скрытый Authorization и отсутствие технических запросов/ключа. В отчёте это `actual_lis_fhir_journal_get_post201_json_redacted`; рабочие БД не затрагиваются.

| Требование | Проверки в репозитории | Что подтверждается |
|---|---|---|
| HTTP/C2, path/query, bearer, Accept/Content-Type, тело POST | `internal/infrastructure/fhir/client_test.go`: `TestReadResourcesAndOriginalSnapshot`, `TestSearchFollowsOpaqueNextWithoutTotal`, `TestCreateOneObservation`; `hisauth/client_test.go`: `TestTechnicalContractAndProbe` | Реальные HTTPS-запросы и исходные JSON-снимки |
| R5 вместо R4; UUID, relative references, LOINC, один basedOn | `fhir/validation_test.go`: `TestRejectMalformedOrders`, `TestObservationProfile`, `TestJSONCaseAliasesAndDuplicateKeys` | Ошибочные ресурсы и неоднозначный JSON отвергаются |
| Строковое значение и серверное issued | `analyses/service_test.go`: `TestOneAttemptOnePOST`, `TestRechecksBeforePOST`; `fhir/client_test.go`: `TestCreateOneObservation`; `tests/system_test.go` | Пустое/длинное значение и completed не отправляются; поддерживаются `5.6` и `Отрицательно`; дата формируется при подтверждении |
| Пустая/многостраничная выдача, completed, неверный тип | `fhir/client_test.go`, `fhir/security_test.go`; `httpui/requests_integration_test.go` | Нет частично успешной или устаревшей очереди при ошибке |
| SSRF/внешний next/reference/fullUrl/Location, циклы | `fhir/security_test.go`: `TestUnsafeNextAndCyclesNeverSendBearer`, `TestInvalidCreateResponsesRemainUnknownAndNeverRetry`; `review_regression_test.go` | Bearer не уходит на чужой URL; алиас порта 443 не обходит защиту цикла |
| TLS CA/hostname, redirects, лимиты, timeout | `fhir/security_test.go`, `hisauth/client_test.go` | Непроверенный TLS и replay запрещены; POST с неизвестным исходом не повторяется |
| OperationOutcome 400/401/403/404/409/500 и другие отказы | `fhir/client_test.go`: `TestHTTPOutcomesAreStructuredAndSafe`, `TestAdditionalOutcomeCodes`; `review_regression_test.go` | Безопасная классификация; diagnostics не попадают в ошибки; POST count=1 для отправленной попытки |
| Refresh single-flight в памяти | `integration/service_test.go`: `TestConcurrentRefresh` | 30 конкурентных вызовов — один refresh |
| Refresh через PostgreSQL | `infrastructure/db/connections_test.go`: `TestPostgresConnectionLifecycle` | Два независимых пула сериализуют refresh; неясный отказ сохраняется после пересоздания Service |
| Refresh между OS-процессами | `tests/refresh_process_test.go`: `TestRefreshAcrossIndependentProcesses` | Два отдельных процесса с собственными пулами/сервисами одновременно получают access; HTTPS refresh count=1 |
| DB migrations/constraints/rollback | `migrations/migrate_test.go`; `infrastructure/db/history_test.go` | up/down/legacy adoption, уникальность обеих пар endpoint/order и endpoint/Observation, FK, отсутствие открытой очереди, отклонение несогласованных снимков |
| Восстановление идемпотентно, разные HIS | `db/history_test.go`; `analyses/recovery_test.go`; `httpui/recovery_test.go` | Восемь конкурентных вставок/повторов дают одну запись; snapshots/saved_at не меняются; совпадающие UUID разных HIS независимы |
| Принятие HIS с потерей ответа; ошибка БД после 201 | `tests/system_test.go`: `TestBinaryRecoveryAndOfflineHistory` | Настоящий бинарник + PostgreSQL: до восстановления 0 строк, затем 1; повтор сохраняет JSON/даты; medical POST count=1 |
| Два оператора | `tests/system_test.go`: `TestBinaryTwoOperatorsAndRevocation` | Разные формы проходят повторное чтение active; два POST от двух попыток, один 201 и один 409; одна локальная запись |
| Отзыв токена | `TestBinaryTwoOperatorsAndRevocation`; FHIR 401/403 tests | Ответ 401 виден оператору; нет автоматического refresh/fallback/replay; история доступна |
| HIS выключена, LIS перезапущена | `TestBinaryRecoveryAndOfflineHistory` | Полные данные пациента/врача/заказа/результата и поиск читаются из PostgreSQL; чтение HIS сообщает недоступность |
| Ошибка ввода не теряет текст, Unicode и повторная отправка | `httpui/perform_test.go`: `TestInvalidResultReturnsSameProtectedForm`; `analyses/service_test.go`: `TestRetryFormDoesNotRenewOrConsumeAttempt`; `scripts/tests/test_perform_script.py` от корня репозитория | Исходный текст экранирован и сохранён, та же действующая попытка, без POST до исправления; 2000 emoji допустимы, 2001 отвергается |
| Старая ссылка на проведение completed | `httpui/perform_test.go`: `TestCompletedPerformRedirectKeepsPinnedHIS` | 303 на read-only карточку с исходным signed snapshot; смена HIS не обходит привязку |
| Пропуск локальной истории после потери страницы | `httpui/history_presence_test.go`; `db/history_test.go`; `TestBinaryRecoveryAndOfflineHistory` | Read-only batch lookup, missing/saved/unknown состояния; после restart пропуск заметен, после ручного восстановления отметка исчезает и POST count остаётся 1 |
| CSRF, Host, signed state, read-only, XSS | `httpui/connection_form_test.go`, `hosts_test.go`, `navigation_test.go`, `perform_test.go`, `recovery_test.go`, `history_test.go` | Чужой Host/Origin, подмена/expiry/stale state и полей блокируются; результаты не редактируются; HTML экранируется |
| Секреты в storage/HTML/логах | `db/connections_test.go`, `secrets/cipher_test.go`, `httpui/*test.go`, `tests/system_test.go` | Credentials зашифрованы; синтетические API/access/refresh и remote diagnostics отсутствуют в HTML и реальных stdout/stderr приложения |

Пути `internal/...` и `tests/...` в таблице относятся к Go-модулю `lis/`; `scripts/...` — к корню репозитория. Это перечень проверяемого поведения, а не утверждение о полном покрытии всех строк кода.

## CI

[Workflow LIS](../.github/workflows/lis.yml) запускает PostgreSQL 15.10, Go из `lis/go.mod`, форматирование и полную команду тестов на PR, изменяющих Go LIS/fixtures/Makefile/workflow, а также после merge в main. Доступ workflow — `contents: read`; checkout не сохраняет credentials. Actions закреплены на проверенных commit SHA, ключи рабочей HIS не используются.

Настройка service container и Go сверена с первичными источниками: [GitHub PostgreSQL service containers](https://docs.github.com/en/actions/tutorials/use-containerized-services/create-postgresql-service-containers), [actions/setup-go](https://github.com/actions/setup-go), [actions/checkout](https://github.com/actions/checkout). Сам запуск на GitHub проверяется после push/открытия PR; локальный запуск той же команды его не заменяет.

## Границы проверки

- Fixture HIS моделирует ответы C2 и уникальность результатов; тесты LIS не доказывают правильность реализации HIS. Human JWT/admin/отзыв refresh на стороне HIS остаются в тестах Льва.
- Одноразовые формы LIS привязаны к процессу; проверка двух процессов refresh не означает распределённую дедупликацию медицинских POST. Итоговую уникальность разных операторов обеспечивает HIS.
- Проверки на синтетических секретах обнаруживают их утечки по проверенным путям. Это не аудит всех возможных конфигураций reverse proxy или стороннего логирования.
- Реальная HTTPS-стыковка с HIS L10 прошла на T8: [результат](t8-acceptance.md), [команда проверки](his-integration.md). Постоянный профиль и ручная демонстрация проверяются отдельно; fixture tests продолжают работать без HIS.

## Замечания №13–14: подключение и история

- `httpui/connection_workflow_test.go`: первый вход, закрытые рабочие страницы, неуспешный handshake, CSRF отключения, блокировка старых форм, сохранение истории без связи и после отключения. Изменение подключения требует явного отключения.
- `integration/service_test.go`: сохранение прежних настроек/названия не расходует сессию; пустые данные не разрывают её. Passive status не вызывает API-key login, фиксирует потерю связи и не возвращает устаревший online после изменения настройки.
- `db/connections_test.go`: имя/флаги сохраняются через другой пул PostgreSQL; отключение переживает создание нового Service. Миграция 4 сохраняет прежние ключи и историю, учитывает старые успешные подключения.
- `db/history_test.go`, `httpui/history_test.go`: одинаковые клинические ID разных HIS остаются разными записями, повтор одного результата идемпотентен. UI показывает источники и исходные идентификаторы, не склеивает похожие строки.
- `scripts/tests/test_connection_script.py`: настоящий JS через Node — GET-опрос, отсутствие пересекающихся запросов, пауза скрытой вкладки, безопасные статусы и отказ сети.
- `make integration-smoke`: тот же новый вход и статус проверяются с настоящей HIS в одноразовых контейнерах. Рабочие базы не используются.

На текущей рабочей БД история пуста. Поэтому точную причину похожих строк на снимке из issue №13 установить по ней нельзя; UI теперь показывает данные для различения источников, но исправление конкретного исторического дубля не заявляется.

## Условный ввод ключа и компактная история

`TestReconnectWithSavedOrReplacementKey` проверяет повторное подключение без нового ключа, явную замену с сохранением Endpoint ID и отклонение пустой замены до изменения настроек/получения токенов. При отклонении выбранный режим и поле ввода остаются доступны для исправления.

`scripts/tests/test_connection_script.py` проверяет переключение той же/другой клиники и замены ключа: hidden/disabled/required, очистку чужого введённого ключа при возврате к сохранённому, обязательный ключ при первом входе. Вместе с прежними проверками статуса и валидации результата это 9 Python/Node tests.

Поиск, пагинация, XSS escaping и различимость источников истории по-прежнему проверяются `httpui/history_test.go`; карточки сохраняют все поля прежней таблицы. Визуальная оценка в браузере требует предоставленного доступа Computer Use и не заменяется этими тестами.

## Ошибки подключения

`httpui/connection_errors_test.go` использует настоящую HTTPS fixture и проверяет понятные сообщения для 401/403/404/429/503, некорректного ответа и недоверенного сертификата. Проверяются role=alert, подсветка поля, открытый ввод замены отклонённого ключа и отсутствие отражённых credentials/remote diagnostics. Неверный адрес не меняет настройки. Ошибки CSRF/версии/выбора/кодирования формы сохраняют 403/400 и отображаются как ошибки без изменений подключения.

`hisauth/client_test.go` отдельно проверяет причины DNS/timeout/cancel/network, различие отклонённого ключа и сервисной сессии, отсутствие повторов credential-запросов и отказ TLS/redirect. Успешное подключение не показывает alert. Неизвестные ошибки имеют общий безопасный текст; их исходный Error() пользователю не отражается.
