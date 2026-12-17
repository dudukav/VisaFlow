# Document Processor

Воркер читает задание [внутреннего контракта v1](../../api/processor/openapi.yaml), получает объект по `objectKey` и возвращает два callback для выбранной попытки: `started` и итог. Локальный стенд заменяет очередь файлом JSON, хранилище каталогом объектов, а получателя callback каталогом квитанций. Воркера можно запускать без Core, PostgreSQL и доступа к сети.

Стенд принимает PDF до 15 МиБ и сверяет размер с заданием. Для синтетического паспорта воркер сначала читает текстовый слой первой страницы через pypdf. Если полный набор полей недоступен, Poppler готовит изображение для Tesseract. В этом режиме воркер отправляет пригодные поля с confidence от 0,85, а номер документа оставляет для ручного ввода. Принятый PDF без пригодных полей получает `processed` с `ocrOutcome: failed`. Остальные типы документов из DTO проходят проверку PDF и возвращают пустой результат для ручного ввода.

Истечение общего бюджета обработки даёт `failed/timeout`. Если локальный OCR завершился ошибкой или истёк его собственный таймаут в пределах общего бюджета, результат поддерживает ручной ввод. Каждый повтор доставки использует те же байты. Локальный получатель сохраняет только первый callback каждого этапа для пары `jobId` и `documentId`. Повтор задания после сохранения итога завершается сразу.

## Локальный запуск

Из корня репозитория запустите команды ниже. Для текстового PDF достаточно Python 3.12 и pypdf. Для сканов также нужны `pdftoppm`, `tesseract` и языковые данные `eng`. На Linux и macOS они доступны через системный менеджер пакетов.

```sh
worker_env="$(mktemp -d)"
python3.12 -m venv "$worker_env/venv"
worker_python="$worker_env/venv/bin/python"
"$worker_python" -m pip install -r backend/processor/requirements-dev.txt

"$worker_python" - "$worker_env" <<'PY'
import json
import shutil
import sys
from pathlib import Path

root = Path(sys.argv[1])
document_id = "11111111-1111-4111-8111-111111111111"
object_key = f"documents/{document_id}.pdf"
target = root / "objects" / object_key
target.parent.mkdir(parents=True)
shutil.copyfile("api/fixtures/mvp1/passport/passport.pdf", target)
job = {
    "version": 1,
    "jobId": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    "documentId": document_id,
    "objectKey": object_key,
    "documentType": "synthetic_passport",
    "contentType": "application/pdf",
    "sizeBytes": target.stat().st_size,
}
(root / "job.json").write_text(json.dumps(job), encoding="utf-8")
PY

cd backend/processor
"$worker_python" -m document_processor \
  --storage-root "$worker_env/objects" \
  --callbacks "$worker_env/callbacks" \
  "$worker_env/job.json"
```

В каталоге `callbacks` будут два файла `<jobId>-<documentId>.started.json` и `<jobId>-<documentId>.final.json`. У эталонной фикстуры итог содержит четыре поля и `ocrOutcome: succeeded`. Код выхода 0 означает, что итог доставлен или уже сохранён. Код 1 означает ошибку записи callback и допускает повтор того же задания. Код 2 означает ошибку чтения задания или его конфигурации.

Проверки из `backend/processor`:

```sh
"$worker_env/venv/bin/ruff" check document_processor tests
"$worker_env/venv/bin/ruff" format --check document_processor tests
"$worker_python" -m mypy document_processor tests
"$worker_python" -m pytest
```
