# Совместный стенд HIS–LIS — T8

Интеграция проверяется с настоящей .NET HIS, а не fixture-сервером. Исходники HIS остаются в отдельном checkout; LIS не меняет её Domain/Application/Infrastructure/API/Web и не переносит закрытые ключи HIS в свой контейнер.

## Версия HIS

На 11.11.2026 интеграционный API отсутствует в HIS `main`. Полная реализация доступна в [L10, PR №23](https://github.com/medsoft-united-system/hospital-information-system/pull/23), основанном на цепочке L3–L9. Проверенный commit: `7a1c190b547202096e35cca83776295e8b02d5f3`.

Нужен доступ к приватному репозиторию и checkout этой версии либо версии после merge всей цепочки. Обычный `main` без этих изменений не заменяет L10. После merge/изменений HIS повторите smoke.

```sh
gh repo clone medsoft-united-system/hospital-information-system ../hospital-information-system
git -C ../hospital-information-system fetch origin feat/lab3-l10-integration
git -C ../hospital-information-system switch --detach 7a1c190b547202096e35cca83776295e8b02d5f3
```

## Одноразовая полная проверка

Нужны работающий Docker Desktop, Python 3, OpenSSL ≥1.1.1 с TLS 1.3 и указанный HIS checkout. Генератор HIS сам находит совместимый OpenSSL; на Mac при необходимости задайте `OPENSSL=/opt/homebrew/opt/openssl@3/bin/openssl`. .NET API и Go LIS собираются в Docker.

Из корня LIS:

```sh
make integration-smoke HIS_DIR=../hospital-information-system
```

Сценарий использует просмотренные инструменты `verify-lab3-integration.py` ветки L10 для выпуска новых сертификатов, настройки администратора/TOTP и синтетических врача, читателя, пациента и назначений через HIS API. Сервисный ключ создаётся через административный API одноразовой HIS и сразу используется защищённой формой подключения LIS. Ни ключ, ни пароли не печатаются и не сохраняются в отчёте. Системное доверие к CA не меняется.

Создаются отдельная Docker-сеть, временные PostgreSQL HIS 17 и LIS 15.10 и контейнеры настоящих API HIS/LIS на свободных loopback-портах. Рабочие контейнеры, тома и настройки не используются. В LIS монтируются только её собственный новый master key и **публичный CA** HIS. Для доступа к временному bind mount smoke запускает контейнеры под UID оператора; штатный LIS image по умолчанию работает под UID 10001.

Проверяются:

1. TLS 1.3, цепочка CA, hostname; отказ TLS 1.2, чужому CA и неправильному имени.
2. Подключение через CSRF-форму LIS, token/testConnection/FHIR metadata.
3. Более 20 реальных назначений, очередь/пагинация/карточка с пациентом и врачом.
4. Подтверждение `Отрицательно` в LIS, результат и неизменённое issued в ЭМК врача/читателя, completed только для чтения, блокировка повторного подтверждения формы.
5. Второй результат `5.6`: HIS отвечает 201, тестовый trigger отклоняет только локальный INSERT. LIS сообщает о несохранённой истории; ручное GET-восстановление создаёт запись, повтор не меняет JSON/saved_at.
6. Настоящий refresh HIS, ротация API key, явное переподключение и отзыв доступа. Нет автоматической повторной отправки результатов.
7. Перезапуск LIS с тем же master key, успешная расшифровка сохранённого ключа, затем остановка HIS: readiness LIS, полные локальные карточки, поиск и настройки остаются доступны.
8. Ровно два результата двух явных проведений в ЭМК и две локальные записи, отсутствие таблицы открытой очереди.

После прогона удаляются только контейнеры/сеть с уникальной меткой данного запуска и временные ключи/БД. Docker build cache и образы сохраняются для повторной проверки. Локальный отчёт без credentials: `docs/local/t8-report.json` (папка исключена из Git). Он содержит source commits/image IDs, выполненные checks и результат cleanup. Повторный запуск перезаписывает только отчёт этого формата. Для повторения без сборки:

```sh
python3 scripts/verify_his_integration.py --his-source ../hospital-information-system --no-build
```

ЭМК проверяется через авторизованный API врача и читателя; отдельный прогон браузерного Blazor UI HIS здесь не заявляется. Страницы и формы Go LIS проверяются через настоящий HTTP с cookies/CSRF.

## Постоянный операторский стенд

Этот режим использует **существующие** настройки HIS. Он не создаёт нового администратора и не сбрасывает базы, TOTP, JWT, Data Protection или master key LIS.

Сначала выполните первоначальную подготовку HIS по её `docs/system-guide-v1.md`: `.env`, локальные настройки БД и security profile. Пароль администратора/TOTP и API key задаются/создаются на стороне HIS. Для LIS нужен собственный `.env` из `.env.example` с `LIS_DB_PASSWORD`.

Укажите каталог прежних сертификатов HIS, например:

```sh
python3 scripts/run_all.py --check \
  --his-source ../hospital-information-system \
  --security-directory /absolute/path/to/existing-his-security \
  --integration-directory /absolute/path/to/existing-his-security-lab3

make run-all HIS_DIR=../hospital-information-system \
  HIS_SECURITY_DIR=/absolute/path/to/existing-his-security \
  HIS_INTEGRATION_SECURITY_DIR=/absolute/path/to/existing-his-security-lab3
```

`--check` проверяет наличие настроек без запуска и записи файлов. Рабочий launcher делегирует `lab3-prepare`/`lab3-run` самой HIS: она выпускает серверный сертификат с SAN `his-api` под прежним CA, экспортирует публичный `lis-ca-cert.pem` и сохраняет прежние JWT/Data Protection/owner token. Затем поднимается LIS с [Compose override](../compose.his.yaml) в общей сети `${LAB3_NETWORK:-medsoft-lab3}`. Чужие или отсутствующие исходные настройки не заменяются автоматически.

Адреса:

- HIS Web: `https://localhost:5101`.
- HIS API на хосте: `https://localhost:5201`.
- LIS: `http://127.0.0.1:8080`.
- Адрес HIS **в форме LIS**: `https://his-api:5201` или `https://his-api:5201/fhir`.

`localhost` внутри контейнера LIS обозначает саму LIS; поэтому для HIS используется DNS alias `his-api`. Публичный CA монтируется read-only. Закрытые TLS/CA/JWT/Data Protection файлы обслуживает только HIS. Не отключайте CA/hostname verification.

Если HIS уже запущена командой `make lab3-run`, можно подключить только LIS:

```sh
HIS_CA_FILE=/absolute/path/to/his-integration/lis-ca-cert.pem \
LAB3_NETWORK=medsoft-lab3 make lis-his
```

Экспортированный CA должен быть доступен пользователю контейнера LIS; штатный экспорт HIS имеет mode 0644. Параметры публичного CA/сети можно сохранить в локальном `.env`; сервисный API key вводится только в UI LIS. Не отправляйте его в чат и не добавляйте в Git.

Ctrl+C у `run-all` останавливает запущенные процессы HIS и приложение LIS. PostgreSQL/тома/ключи сохраняются; `down -v` не вызывается. Отдельные `make run` и `make demo` HIS не изменены. Предполагаются штатные порты 5101/5201/5432 HIS и 8080 LIS; они должны быть свободны от другого стенда.

Постоянный launcher проверен unit/preflight-проверками. Полный запуск с вашим прежним профилем зависит от его наличия и состояния; в этой сессии выполнен полный **одноразовый** стенд, а рабочий профиль/администратор пользователя не использовались.

## Сценарий ручного показа

1. Открыть HIS и войти администратором с TOTP. Создать/проверить сервисный аккаунт LIS и получить его API key через UI HIS.
2. В LIS сохранить адрес `https://his-api:5201` и ключ, явно проверить подключение.
3. В HIS под врачом создать назначения пациенту, включая повтор одного исследования с новым ID. В LIS обновить очередь, открыть пациента/врача/LOINC/комментарий.
4. Ввести результат в LIS, подтвердить, открыть локальную историю. В HIS под врачом и читателем показать то же значение и дату; выполненная карточка LIS неизменяема.
5. В Docker Desktop остановить только контейнер API HIS, оставив LIS и её PostgreSQL включёнными. Очередь показывает недоступность, локальная история открывается полностью.
6. Для контролируемых отказов и восстановления выполнить `make integration-smoke`; не создавать сбои в рабочей медицинской БД.

Результат проведённой автоматической приёмки: [T8 acceptance](t8-acceptance.md). Окончательный показ на рабочем профиле и повтор после merge HIS выполняются отдельно.
