# CloudBox — аудит 2026-12-01

## Заключение и границы

В текущем локальном дереве исправлены два воспроизводимых дефекта desktop sync-клиента: небезопасные пути из ответа сервера и обработка неполного снимка как удаления файлов. В Flutter-клиенте добавлена проверка завершённости скачивания перед открытием, защита от повторного нажатия и от открытия после смены аккаунта. Обновлены две зависимости по подтверждённым бюллетеням; эксплуатация этих зависимостей в рабочем серверном маршруте не доказана.

Это аудит выбранных границ, а не заключение об отсутствии уязвимостей. Production не изменялся. Исправленный APK собран локально; установка и физические проверки координируются основным аудитом. Пользовательские данные и внешние получатели в тестах не использовались.

- **Демонстрация:** кандидат пригоден для изолированной демонстрации файловых сценариев с оговорками ниже.
- **Ежедневное использование:** OPEN — не завершены длинные фоновые/офлайн прогоны, обновление установленной версии, восстановление из резервной копии и проверка конфликтов независимыми клиентами.
- **Публичный релиз:** BLOCKED — APK подписан Android Debug; физическая матрица, полная проверка прав и миграций не завершена. Production по-прежнему не содержит эти исправления.

## Baseline, исходники и среда

- Repository: `C:\Users\andrk\OneDrive\Desktop\cloudbox`.
- Исходная ветка main, SHA `4a3baaa79c0903f29c41e650e79e9436dc80906f`.
- Создана ветка `audit/cloudbox-2026-12-01`. Коммитов/публикации не делалось.
- До аудита: 75 строк dirty/untracked в `evidence/baseline-status.txt`. SHA в `evidence/baseline-sha.txt`.
- В частности `internal/storage/s3.go`, `s3_range_test.go`, OIDC/FCM/AI, миграции, Android Mango ID, CI и другие изменения существовали заранее. Они сохранены и не приписываются этому аудиту.
- Прочитаны README, mobile/README, предыдущий docs/AUDIT-2026-11-30.md, конфигурация, access/file/version/share/WebDAV/auth/identity/sync/mobile исходники. AGENTS.md/SECURITY.md/ADR в репозитории не найдены при инвентаризации.
- Windows amd64; Go1.27.4; Node24.22.1; Flutter3.47.7 stable / Dart3.13.5; framework abaf9c5237. Go-модуль 1.27.4.
- Сборка Android: compileSdk37, targetSdk36, minSdk24, package `ru.mangoecosystem.cloudbox`, versionName1.0.0/code1.
- Сервер: собственный Go backend, PostgreSQL, Redis rate limiting при конфигурации; local/S3 blobs; REST/WebDAV/CalDAV/CardDAV/WOPI; браузерный UI. Шифрование серверных blobs не равно браузерным E2E-папкам.
- Тестовые Linux-бинарники CGO_ENABLED=0, GOOS=linux, GOARCH=amd64 запускались на VPS. Для каждого прогона отдельный временный PostgreSQL17 Alpine контейнер `audit-cloudbox-*`, 384 MiB/1 CPU, порт только127.0.0.1, случайные реквизиты. Рабочие БД/volumes/env не подключались. Сервер E2E слушал только loopback, отдельный временный data/tmp, без SMTP/FCM ключей. Контейнеры удалялись finally.

## Реестр находок

### CB-01 — путь удалённого файла выходит за локальную папку синхронизации

**Категория:** local filesystem trust boundary; **серьёзность:** High при подключении к злонамеренному/скомпрометированному серверу либо подмене HTTP-ответа; **CWE-22**; **статус:** DONE в unit/integration httptest, production не обновлён.

`internal/syncclient/syncclient.go:284`, новая проверка `internal/syncclient/paths.go:16`; baseline SHA выше. `entries[].path` принимался как доверенный и передавался в локальные файловые операции. `../outside.txt` позволяет записывать вне sync-root с правами процесса. Имена `.cloudbox-sync.json`/`.cloudbox-trash` затрагивают внутреннее состояние. Это не доказательство обхода backend ACL обычным пользователем.

Безопасное воспроизведение: TestRemoteTreeRejectsUnsafePathsBeforeWriting, синтетический httptest сервер, отдельный t.TempDir. До исправления тест отклонения падал: unsafe remote path accepted (`evidence/sync-path-before.log`). После исправления отвергается весь снимок до reconciliation: traversal, абсолютные/Windows пути, служебные имена, ADS, DOS devices, неоднозначные сегменты, существующие symlink-компоненты, дубликаты точных путей. Unicode-путь с пробелом и emoji успешно скачивается.

Регрессия: `go test ./internal/syncclient -count=1`, затем общий suite, exit0. **Остаточный риск:** Lstat не устраняет TOCTOU при одновременной локальной подмене пути; нет полноценного rooted-filesystem API. Варианты case-insensitive aliases и враждебный локальный процесс требуют отдельной проверки. Новый portable filename policy намеренно отвергает имена, непереносимые на Windows.

### CB-02 — неполный успешный снимок убирает подтверждённые файлы с исходных путей

**Категория:** целостность синхронизации; **серьёзность:** High для сохранности/доступности локального дерева; **CWE-20**; **статус:** DONE в synthetic tests.

`internal/syncclient/syncclient.go:298`. Ответ HTTP200 `{}`, отсутствие entries либо entries:null воспринимались как пустой список; неизменённый локальный keep.txt перемещался в `.cloudbox-trash`. Постоянное уничтожение не воспроизводилось: файл уходил в локальную корзину, но исчезал с рабочего пути. Неполный ответ прокси/ошибка сервера могла выглядеть как удаление пользователем.

До: `evidence/sync-incomplete-before.log` показывает accepted и отсутствие исходного файла. После: снимок требует etag и ненулевой entries; unchanged требует совпадающий уже известный etag. Валидный `entries:[]` разрешён. Тесты дополнительно сохраняют файл при401/403/503. Положительный Unicode download проходит. Миграция состояния не нужна.

**Остаточный риск:** корректный по форме ложный снимок с валидным пустым entries всё ещё означает удаление; нужны versioned tombstones/подтверждение массового удаления для защиты от логической ошибки сервера. 404 удалённого sync-root и смена username в одной локальной папке остаются отдельными OPEN сценариями.

### CB-03 — незавершённый preview и смена аккаунта во время скачивания

**Категория:** mobile integrity/privacy/UX; **серьёзность:** Medium; **CWE-20** для непроверенного размера; **статус:** DONE для helper tests/build, IMPLEMENTED_NOT_VERIFIED на устройстве.

`mobile/lib/screens/files.dart:98`, `mobile/lib/preview_download.dart:10`, `mobile/lib/screens/settings.dart:93`. Ранее внешнему viewer передавался результат addStream без проверки node.size; временный путь составлялся из серверных id/name, не проверялся текущий аккаунт после ожидания, повторные нажатия запускали параллельное открытие. Не заявляется подтверждённая межаккаунтная серверная утечка: это проверка клиентского жизненного цикла.

Теперь: безопасное имя из SHA256(id)+уникальный суффикс+простое расширение, отдельный каталог аккаунта, .part до завершения, точный размер, timeout60с, close finally, очистка неудачных файлов, проверка аккаунта и mounted до передачи viewer, блокировка повторных открытий и видимый индикатор. Logout удаляет scoped preview cache best effort.

Четыре теста `mobile/test/preview_download_test.dart`: разрешённое открытие точных байтов; truncated/oversize/network failure без открытия; logout во время stream без открытия; viewer failure с удалением кеша. Flutter suite21 PASS+1 live SKIP. До-исправительный UI-прогон этого дефекта не записан; первичная причина подтверждена чтением исходника, новые тесты проверяют итоговое поведение.

**Остаточный риск:** внешний viewer может сохранять собственную копию; кэш уже открытых файлов живёт до выхода/очистки ОС. Disk-full, убийство процесса, TalkBack и одновременный logout на реальном устройстве ещё не измерены.

### CB-04 — уязвимые версии зависимостей, уточнённая достижимость

**Категория:** dependency hygiene; **серьёзность:** потенциальный DoS, runtime reachability не подтверждена; **статус:** DONE обновление/проверки.

- [GO-2026-7029](https://pkg.go.dev/vuln/GO-2026-7029): go-smtp0.24.0 →0.25.1. Бюллетень касается SMTP Server.Serve/BDAT. В этом проекте сервер используется `internal/mail/mailtest` и loopback тестовым helper; production почтовый модуль — SMTP-клиент. Это не доказанный удалённый DoS CloudBox.
- [GO-2026-4945 / CVE-2026-34986](https://pkg.go.dev/vuln/GO-2026-4945): go-jose/v4 4.0.5 →4.1.4. Бюллетень описывает JWE decrypt panic; запись помечает все символы, scanner показывает JWS Verify/ParseSigned в OIDC. В inspected CloudBox OIDC пути JWE decrypt не найден. Эксплуатация не воспроизводилась.

Scanner закреплён: `go run golang.org/x/vuln/cmd/govulncheck@v1.1.4 ./...`. До: tool status3 (go run shell1), две находки. После: exit0, No vulnerabilities found — только результат базы/сканера на эту дату, не общая гарантия. Изменены две версии; остальные версии не обновлялись. `dependency-mod.diff`/`dependency-sum.diff` относительно непосредственного pre-update дерева. Auth/API на PostgreSQL, mail/oidc и полный локальный Go suite повторены.

### Не подтверждено: FFmpeg playlist → SSRF

`internal/media/protocol_security_test.go` прогоняет реальный FFmpeg с HLS, переданным как video/mp4, и loopback HTTP trap. До изменения production кода trap не был вызван, тест PASS: FFmpeg ограничил сетевой протокол. Запуск в контейнере без сети, read-only rootfs, cap-dropALL, no-new-privileges, tmpfs96MiB,384MiB/1CPU. Никакого SSRF исправления не приписывается этому аудиту. Это один отрицательный сценарий, не доказательство безопасности всех demuxers/локальных file URL/кодеков.

## Проверки и доказательства

Все ниже — 2026-12-01; пути относительно этой папки. PowerShell маркирует stderr Go как NativeCommandError даже при успешном exit; оценивался явный exitcode процесса.

| Команда/сценарий | Результат и граница | Доказательство |
|---|---|---|
| go test ./... до | exit0; без DB env integration skipped | evidence/go-baseline.log |
| flutter test до, cwd mobile |17 PASS,1 live SKIP,exit0|evidence/flutter-baseline.log|
| Новые sync tests до |exit1, два воспроизводимых класса дефектов|evidence/sync-path-before.log; sync-incomplete-before.log|
| go test ./... -count=1 после |exit0; DB tests отдельно ниже|evidence/go-after.log|
| go vet ./... |exit0|evidence/go-vet.log|
| flutter test после |21 PASS,1 live SKIP,exit0|evidence/flutter-after.log|
| API/auth test binaries, PostgreSQL17 отдельный DB |exit0, integration выполнены, не skipped|evidence/postgres-tests.log|
| python3 run-e2e.py → scripts/e2e.py на loopback |67 OK,0 ошибок,exit0|evidence/e2e.log|
| FFmpeg synthetic playlist test |exit0, baseline already PASS|evidence/media-network-before.log|
| flutter build apk --release |exit0,52.7MB,debug signing|evidence/release-build.log; apk-metadata.txt|
| govulncheck1.1.4 до/после |2 reports→exit0; scope caveats выше|evidence/govulncheck.log; govulncheck-after.log|
| go test ./... -count=1 после deps |exit0|evidence/go-after-deps.log|
| PostgreSQL API/auth после deps |exit0|evidence/postgres-after-deps.log|

E2E выполнялся до обновления зависимостей; после обновления повторены затронутые auth/mail/oidc и API DB tests. Полный E2E включает создание/чтение файлов, range, версии/restore, rename/copy, trash/restore, upload quota, password publicshare, subtree isolation, revoked link, чужой Origin, чужой файл, неадмин, WebDAV PUT/MOVE/COPY/DELETE и отзыв app password. Это 67 утверждений, не67 независимых пользователей.

APK SHA256: `1DA42302CE023DA38EDA37AA8CE6ABB745A525DA9F82DF3EF2F84E60DE6FB2BF`.
Сертификат SHA256: `822270101012f4b63a641d1eb447deeeb5752dccc8b8a0d7d92b28c6b71825c0`, DN Android Debug. Старый APK21Nov не использован как результат новой сборки.

## Матрица прав

| Субъект/действие | Ожидание | Проверка/статус |
|---|---|---|
| Анонимный → WebDAV |401|DONE E2E|
| Анонимный → publicshare без пароля/неверный пароль |нет списка|DONE E2E|
| Получатель password share → потомок |read; вне дерева deny|DONE E2E|
| Получатель отозванной ссылки |deny|DONE E2E|
| Обычный Bob → чужой файл и admin API |deny|DONE E2E|
| Владелец → текущая/историческая версия, trash restore |allow|DONE E2E|
| App password → WebDAV |allow до revoke,deny после|DONE E2E|
| Native login proof → replay/expired/revoked proof |deny|DONE API DB tests|
| Другой пользователь → FCM device binding |ownership enforced|DONE API DB tests; не live delivery|
| Первое создание пользователя → admin без grant |deny|DONE PostgreSQL bootstrap test|
| OIDC identity другого issuer/subject → привязка |isolated; last-method protections|DONE PostgreSQL identity tests|
| Shared read-only/write/group, public version URLs, thumbnail revoke |read code checks; всю матрицу не прогоняли|OPEN|
| Logout/revoke → каждый browser/SSE/WebSocket/cache путь |неполный охват|OPEN|
| Ограниченные/moderator роли |отдельной backend moderator роли для файлов не установлено|NOT_APPLICABLE к этому набору файлов; admin/user/share проверяются|

SQL значения в просмотренных access/auth/share/file путях параметризованы; это выборочный review, не доказательство отсутствия SQLi во всём репозитории. Media exec использует аргументы без shell; full shell injection/backup/path audit остаётся OPEN. OIDC/private-network transport tests есть и проходят; все mail/WOPI/AI/S3 SSRF настройки целиком не сертифицированы.

## Мобильная готовность и MASVS/MASTG

Применены категории OWASP MASVS2.1.0/MASTG2.0.0; это матрица покрытия, не сертификат и не заявление о прохождении каждого test ID.

| Область | Фактический результат | Статус |
|---|---|---|
| STORAGE |secure storage для реквизитов, allowBackup=false; offline cache/account isolation unit tests; preview cleanup добавлен|DONE source/unit; физическая forensic проверка OPEN|
| CRYPTO |native E2E decrypt не реализован; server encryption не называется E2E|NOT_APPLICABLE к native E2E, заявленная функция отсутствует|
| AUTH |app passwords, Mango ID PKCE callback, DB replay/revocation tests|DONE API; physical refresh/SSO/logout OPEN|
| NETWORK |HTTPS поддержан; usesCleartextTraffic=true для standalone HTTP, UI предупреждение|OPEN policy risk: HTTP передаёт пароль/файлы открыто, для Internet толькоHTTPS|
| PLATFORM |launcher/callback exported по назначению; scoped preview, внешнее открытие; merged-manifest/provider attack matrix не завершена|OPEN|
| CODE |unit/build/vet/scanner выполнены; release debug certificate|BLOCKED публичная подпись|
| RESILIENCE |root/tamper/obfuscation threat model не определён|OPEN; не обязательный blanket root ban|
| PRIVACY |FCM выключается отдельно, polling безGMS; содержание уведомления/копии внешнегоviewer требуют device review|OPEN|

Мобильные **чат, почта и расшифровка E2E-папок отсутствуют** в inspected Flutter screens, подтверждено README и исходниками. Доступны веб-функции/PWA; наличие backend talk/mail не означает native readiness. Native Files On-Demand нет: ручное скачивание отдельных offline файлов нельзя называть этой моделью. Conference capacity не измерялась реальным media, любые лимиты участников не подтверждены.

## Синхронизация независимых клиентов и ограничения

Выполнено: httptest server↔desktop sync с malformed tree, unsafe path, Unicode и401/403/503; API E2E независимыми HTTP client cookie jars на синтетических владельце/другом пользователе/госте; Flutter stream lifecycle tests. Это **не** полный Web↔Android↔Android прогон.

Для завершения: два физически независимых Android, Web как третий клиент;100 текстовых/файловых операций с client identity/version/hash, обрывом сети, убийством процесса,403/revoke, конфликтом двух редакторов и восстановлением сети. Сравнить server state+localDB+UI, очередь и хеши, отсутствие дублей/потерь. Протокол и trace должен сохранять timestamps без credentials. Полные100 операций, convergence≤5с,20cold/20warm p95,200msfeedback, battery/traffic/memory budgets не измерялись. **BLOCKED:** второй физический Android отсутствует; одинGalaxy контролируется общим аудитом. Emulator/unit не заменяет второй аппарат.

OPEN: потерянный ответ CompleteUpload/повтор завершения, sync-root404 recreate, аккаунт switch в одной desktop sync папке, case-insensitive collisions, upgrade на существующей БД, восстановление backup. Локальная offline копия не удаляется автоматически при удалённом revoke; требуется продуктовая политика и проверкаUX, её нельзя считать гарантированно отозванной копией.

## UX: одно улучшение

| До | После | Проверка |
|---|---|---|
| Тапы по файлу запускали повторные скачивания без постоянного busy state |Скачивание с индикатором/semantics, блокировка повторного открытия, понятная ошибка неполного файла|helper tests и сборка; физический UI OPEN|
| Скачанный результат открывался без проверки объёма/аккаунта |Проверка размера и актуального аккаунта; .part не попадает viewer|4 unit tests|
| Временные preview не имели lifecycle аккаунта |Scoped cache и best-effort logout cleanup|source/helper; Android filesystem test OPEN|

Это экспертная инженерная проверка, не исследование с пользователями. TalkBack,200%font,touch48dp, контраст и p95 на устройстве ещё не подтверждены. Другие улучшения не реализовывались: (1) cancel/retry queue — средняя сложность, проверить restart/idempotency; (2) квота локального cache — средняя, риск удаления нужной offline копии, отдельный cache/offline UI; (3) экран конфликтов — высокая, требует server version contract, критерий ни одна версия не теряется; (4) аудит ссылок/устройств — средняя, privacy минимизацияIP/имён, критерий отзыв прекращает новые запросы. Эти кандидаты не заменяют уже существующие offline/queue функции.

## Изменения и выпуск

Собственные изменения: syncclient.go + paths.go + path_security_test.go; media/protocol_security_test.go (guard only); preview_download.dart + preview_download_test.dart; точечные изменения mobile/screens/files.dart и settings.dart; уточнениеmobile/README; две версииgo.mod/go.sum; текущая папка отчёта. CI/FCM/OIDC/AI/S3 исходный dirty код не включать как новую работу без отдельногоreview.

PR описание в PR.md. Коммит намеренно не создан: repo содержит большое независимое dirty дерево. Перед созданиемPR выделить эти изменения по baseline, а не включать весь git diff. На production ничего не переносилось.

Запуск: Go tests как выше; Flutter tests из mobile; isolated runners run-db-tests.py/run-e2e.py требуют Linux, Docker, staging binaries. Не направлять scripts/e2e.py на рабочий CB_URL: он создаёт/удаляет тестовые объекты. Реквизиты runners случайные и только для временной БД, используются env, не печатаются.

Новых schema migration у этих исправлений нет. Обновление на существующей тестовой БД и restore из offsite backup ещё OPEN; снимок/архив не является проверкой восстановления. Для выпуска предварительно сохранить предыдущие binary/APK/config и проверяемый backup, затем протестировать staging и подписать APK production ключом. Откат — предыдущий бинарник/APK с сохранением базы; не делать git reset/checkout всех dirty файлов. Откат sync фиксов возвращает обнаруженный риск, предпочтительнее исправляющий hotfix. Полноценная независимая review и controlled rollout ещё требуются.
