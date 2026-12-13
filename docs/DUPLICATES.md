# Одинаковые файлы

В разделе использования места нажмите «Найти копии». Нажмите имя, чтобы открыть папку и свойства файла. Файлы остаются на месте. Одинаковое содержимое определяется по SHA-256 и размеру текущей версии. Поиск охватывает собственные непустые файлы вне корзины, исключает E2E и не обращается к ИИ. В панели администрирования рядом с локальным сравнением версий доступен флаг «Разрешить поиск копий файлов».

GET /api/duplicates?offset=0 требует сеанс пользователя. Возвращаются items и more. Каждая строка содержит group, id, name, size и copies. Идентификатор группы действует в рамках текущего состояния хранилища. Сортировка по размеру от больших файлов к маленьким. На странице до 100 файлов. Группа может продолжаться на следующей странице. При параллельных изменениях начните заново с нулевого смещения. Ошибка 400 означает недопустимое смещение, 403 — отключение функции администратором.

# Duplicate files

Select Find duplicates near storage usage. Open a file name to review its folder and properties. The report only reads current versions of your own nonempty files, excluding trash and end-to-end encrypted files. Matches use SHA-256 and size. No files are deleted. The administrator can disable the report with disable_duplicates.
