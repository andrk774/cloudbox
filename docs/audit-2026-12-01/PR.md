# PR: сохранять локальные файлы при некорректном sync tree и безопасно открывать Android preview

Desktop sync раньше принимал пути вне своей папки и считал успешный, но неполный JSON-снимок удалением файлов. Теперь весь снимок проверяется до файловых изменений; запрещены traversal/служебные пути, неполные snapshots и несогласованный unchanged. Валидное пустое дерево и Unicode работают.

Flutter preview открывается только после полной загрузки в scoped временный каталог и повторной проверки текущего аккаунта. Повторные нажатия не запускают новые открытия, отображается состояние загрузки; неудачные partial удаляются. Logout очищает preview cache текущего аккаунта. Обновлены go-jose4.1.4/go-smtp0.25.1 по бюллетеням, без заявления о подтверждённой эксплуатации production.

Проверено: Go suite/vet; Flutter21PASS+1liveSKIP; изолированные PostgreSQL API/auth;67 E2E утверждений files/share/WebDAV/quota; release APK build;govulncheck1.1.4 после=exit0. До исправления sync regression tests падали. Полная физическая матрица,production signing,backup restore и long-running background tests остаютсяOPEN/BLOCKED — см.REPORT.md.

Не включать другие75 baseline dirty/untracked изменений в этот PR. S3 range fix, OIDC/FCM/AI и CI существовали до аудита. Коммит/деплой не выполнены.
