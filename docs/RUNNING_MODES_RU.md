# CloudBox: отдельно и в Mango Ecosystem

![Вход CloudBox](screenshots/launch-cloudbox.png)

Публичная форма без пользовательских файлов, снята 3 декабря 2026.

Проверено по файлам проекта 3 декабря 2026. Команды рассчитаны на PowerShell, если явно не указан Linux. Docker-команды запускаются из корня соответствующего проекта. Для контейнерной сборки нужны Git и Docker Engine/Compose v2; Windows — Docker Desktop с Linux containers. `docker compose config --quiet` проверяет конфигурацию, не выводя секреты.


## Без экосистемы

```powershell
git clone https://github.com/andrk774/cloudbox.git
cd cloudbox
if (-not (Test-Path .env)) { Copy-Item .env.example .env }
notepad .env
New-Item -ItemType Directory -Force backups
```

Укажите независимые случайные `CB_SECRET`, `DB_PASSWORD`, `CB_TURN_SECRET`, `CB_PUBLIC_URL=http://localhost:8080`, `CB_STORAGE=local`, `CB_ALLOW_REGISTRATION=false`. TURN-секрет требуется при разборе текущего Compose даже без профиля `talk`. Не меняйте `CB_SECRET` при каждом запуске. На Linux каталог backups должен быть доступен uid 1000.

```powershell
docker compose config --quiet
docker compose up -d --build
docker compose ps
Invoke-RestMethod http://localhost:8080/healthz
docker compose exec app cloudbox useradd -admin YOUR_USERNAME YOUR_TEMP_PASSWORD
```

Последняя команда создаёт первого администратора: замените оба значения. Пароль в аргументах может попасть в историю/список процессов — выполняйте через доверенную локальную консоль, не сохраняйте команду в отчёт, затем смените временный пароль. Откройте `http://localhost:8080`, войдите и загрузите небольшой тестовый файл. База — том `pgdata`, файлы — `appdata`, резервные копии — `backups`.

Одновременно с SocialNet назначьте `APP_PORT=8082`, `CB_PUBLIC_URL=http://localhost:8082`; измените URL healthcheck. Для HTTPS, S3, Collabora и TURN существуют отдельные профили, описанные в README. Профиль `office` запускает Collabora, не Mango Docs/ONLYOFFICE.

## В экосистеме

### Подготовка Mango ID и режим входа

Сначала выполните [общую инструкцию Mango Ecosystem](https://github.com/andrk774/mango-ecosystem/blob/main/docs/RUNNING_RU.md). База приложения остаётся отдельной; общую БД пользователей между сервисами подключать нельзя.

Важная граница версии: описанный ниже контракт Mango ID присутствует в текущих исходниках рабочей разработки, но не обязательно в опубликованном default branch этого приложения. В этой публикации обновляется документация, а не весь накопленный код. Перед включением выполните указанную проверку исходника. Если файл отсутствует, используйте самостоятельный режим и дождитесь выпуска интеграции; одни переменные окружения её не добавляют.

Первое подключение делайте в `hybrid`: сохраняется местный вход и появляется Mango ID. После проверки и привязки существующих аккаунтов можно выбрать `ecosystem` — местный вход отключается. Связь определяется `issuer + sub`, совпадение email не выдаёт доступ и не переносит данные. Права администратора каждого приложения проверяются отдельно; единое назначение владельца во всех сервисах не считается завершённым.

Проверка: `Test-Path internal/config/auth.go`. В `.env` у соответствующей сборки:

```dotenv
CB_AUTH_MODE=hybrid
CB_MANGO_ISSUER=https://id.YOUR_DOMAIN/realms/mango-ecosystem
CB_MANGO_CLIENT_ID=cloudbox-web
CB_MANGO_CLIENT_SECRET=REPLACE_WITH_PRIVATE_CLIENT_SECRET
CB_PUBLIC_URL=https://cloud.YOUR_DOMAIN
CB_OIDC_LINK_BY_USERNAME=false
```

У CloudBox сервис `app` использует `env_file: .env`, поэтому эти настройки передаются ему напрямую. Создайте confidential Code + PKCE клиент `cloudbox-web`: callback `https://cloud.YOUR_DOMAIN/api/auth/oidc/mango/callback`, backchannel `https://cloud.YOUR_DOMAIN/api/auth/oidc/mango/backchannel-logout`. Примените `docker compose up -d --build app`, подключите общий HTTPS proxy и проверьте вход/привязку.

Общий OIDC-провайдер `CB_OIDC_*` и Mango-провайдер `CB_MANGO_*` — разные настройки. Для старого checkout без Mango-контракта можно подключить обычный OIDC по README, callback `/api/auth/oidc/callback`; не смешивайте его с `/mango/callback`.

## Мобильный клиент, DAV и документы

Flutter-клиент: `mobile/README.md`; серверный Compose сам не собирает APK. Для WebDAV/CalDAV/CardDAV создавайте пароль приложения, особенно при включённой 2FA. После смены централизованного username обновите логин/URL во внешних DAV-клиентах.

Mango Docs использует файловое ядро CloudBox. В экосистеме это расширение работающей установки, а не повод поднять вторую независимую CloudBox поверх её БД. [Инструкция Docs](https://github.com/andrk774/mango-ecosystem/blob/main/mango-docs/docs/RUNNING_RU.md).

## Проверка результата

Успешный healthcheck означает доступность процесса, а не готовность всех функций. В чистом профиле браузера проверьте вход, выход, повторный вход и сохранение тестовых данных после перезапуска. Для Mango ID дополнительно проверьте возврат на исходный сервис, выход и повторный вход уже связанного пользователя. Не проверяйте это массовыми операциями над рабочими аккаунтами.

## Обновление, остановка и резервные копии

1. Запишите текущий commit (`git rev-parse HEAD`), тег образа и список действующих Compose-файлов. На рабочем сервере сохраняйте все overlays, а не только базовый файл.
2. Сохраните БД, пользовательские файлы и секреты в закрытую копию вне сервера. Проверяйте восстановление в отдельную пустую БД; архив без проверки восстановления недостаточен.
3. Обновляйте чистый checkout через `git pull --ff-only`. При локальных изменениях сначала сохраните их; `reset --hard` здесь не нужен.
4. Повторите команду сборки/запуска из выбранного режима, проверьте health и вход. Миграции могут потребовать отдельного плана отката БД; возврат старого образа не всегда достаточен.
5. Для обычной остановки замените `up -d --build` на `stop`, сохранив все `-f`, `--env-file` и project name. Затем `start`. **Не используйте `down -v`: это удаляет тома.**

## Если не работает

| Симптом | Проверка |
| --- | --- |
| Docker daemon недоступен | Запустите Docker Desktop с Linux containers; `docker version` должен показать Client и Server. |
| Порт занят | Проверьте `Get-NetTCPConnection -State Listen`; меняйте только внешний порт и соответствующий публичный URL. |
| Контейнер перезапускается | `docker compose … ps`, затем `logs --tail 100` нужного сервиса; не публикуйте журналы с токенами. |
| База отвергает пароль | Изменение `.env` не меняет пароль существующего пользователя PostgreSQL. Согласуйте пароль с БД, не удаляйте том. |
| `invalid_redirect_uri` | URI клиента должен точно совпасть с HTTPS-доменом и callback, включая путь. |
| Вход возвращает на форму | Проверьте часы сервера, HTTPS, Secure cookies, issuer, клиентский секрет и доверенные proxy. Не отключайте проверку TLS. |
| На телефоне не открывается localhost | На Galaxy localhost — сам телефон. Используйте доступный адрес сервера, HTTPS и проверьте маршруты VPN. |
| Письмо не пришло | Mailpit — локальный почтовый приёмник. Для внешней почты нужны SMTP, корректный отправитель, SPF/DKIM и проверка доставки. |

Секреты, `.env`, дампы, журналы, cookies и данные пользователей в GitHub не загружаются. В примерах ниже/выше значения-заглушки нужно заменить своими.

### Доступ к локальному порту

В некоторых ревизиях Compose порт приложения публикуется на всех сетевых интерфейсах. Для локальной проверки ограничьте привязку `127.0.0.1` либо доступ брандмауэром; проверяйте итоговый `docker compose config` перед запуском.
