# Инструменты ИИ: cloudbox

Подключён пакет `mango-ai-quality`: официальные SDK OpenAI/Anthropic и tiktoken.
Общий исходный пакет: `tools/ai-quality` репозитория `mango-ecosystem`.

```powershell
$aiRoot = Read-Host 'Путь к tools/ai-quality в репозитории mango-ecosystem'
$aiPython = Join-Path $aiRoot '.venv/Scripts/python.exe'
& $aiPython scripts/ai-quality.py doctor
& $aiPython scripts/ai-quality.py validate
& $aiPython scripts/ai-quality.py tokens README.md --chunk-size 800
# Требуются OPENAI_API_KEY и выбранная модель; максимум 3 платных запроса:
& $aiPython scripts/ai-quality.py run --provider openai --model <model> --limit 3 --report ai-report.json
```

Для Claude: `--provider anthropic`, `ANTHROPIC_API_KEY` и доступная модель Claude.
`MANGO_AI_PROXY` задаёт прокси только этой утилиты; `MANGO_AI_BASE_URL` — доверенный HTTPS шлюз.
Ключи не добавляются в репозиторий. Повтор при ошибке отключён, ответ ограничен 512 токенами.

`validate` проверяет набор без сети. `run` проверяет провайдера на синтетических данных:
извлечение фактов, отсутствие выдуманных значений и устойчивость к инструкции внутри документа.
Это отдельная проверка качества модели, не проверка авторизации или интерфейса приложения.
Отчёт содержит хеш ответа и результат; тексты ответов не сохраняются.
`tiktoken` считает текст; служебная разметка сообщений, изображения и инструменты не включены.
Для подготовки фрагментов: `tokens document.txt --chunks-out chunks.jsonl` (файл создаётся только если ещё не существует).

Общий шлюз `ai` репозитория `mango-infrastructure` поддерживает Claude через официальный Anthropic SDK.
Для включения требуется ключ оператора и модель в разрешённом списке приложения; текущие боевые настройки автоматически не заменяются.
