"""Consume a v1 job and deliver callbacks without depending on Core's storage."""

from collections.abc import Callable
from math import isfinite
from pathlib import Path
from tempfile import TemporaryDirectory
from time import monotonic, sleep
from typing import Literal, Protocol

from .contract import MAX_BYTES, Job, RecognizedField, Result
from .ocr import FIELD_KEYS, Extraction, ExtractionError, InvalidDocument, extract_passport


class StorageError(OSError):
    """The object couldn't be retrieved."""


class SizeExceeded(StorageError):
    """The object is larger than the permitted size."""


class CallbackDeliveryError(OSError):
    """The callback was not acknowledged after bounded delivery attempts."""


class ObjectStorage(Protocol):
    def download(
        self, object_key: str, target: Path, *, max_bytes: int, deadline: float
    ) -> None: ...


def time_left(deadline: float) -> float:
    remaining = deadline - monotonic()
    if remaining <= 0:
        raise TimeoutError
    return remaining


class Worker:
    def __init__(
        self,
        *,
        storage: ObjectStorage,
        callback: Callable[[bytes], None],
        timeout: float = 30,
        temp_root: Path | None = None,
    ) -> None:
        if not isfinite(timeout) or timeout <= 0:
            raise ValueError("the processing timeout must be a positive finite number")
        self.storage = storage
        self.callback = callback
        self.timeout = timeout
        self.temp_root = temp_root

    def process(self, job: Job) -> None:
        self._deliver(job.encode_callback({"status": "started"}))
        result = self._process_document(job)
        self._deliver(job.encode_callback(result))

    def _deliver(self, payload: bytes) -> None:
        # Retry exactly the same bytes. Core applies at most one callback of each phase per attempt.
        for delay in (0.05, 0.1):
            try:
                self.callback(payload)
                return
            except OSError:
                sleep(delay)
        try:
            self.callback(payload)
        except OSError:
            raise CallbackDeliveryError("callback delivery failed") from None

    def _process_document(self, job: Job) -> Result:
        deadline = monotonic() + self.timeout
        try:
            with TemporaryDirectory(prefix="visaflow-document-", dir=self.temp_root) as work:
                source = Path(work) / "document.pdf"
                self.storage.download(
                    job.object_key, source, max_bytes=MAX_BYTES, deadline=deadline
                )
                time_left(deadline)
                rejection = _validate_download(source, job.size_bytes)
                if rejection is not None:
                    return {"status": "rejected", "rejectionCode": rejection}
                result = extract_passport(
                    source,
                    timeout=time_left(deadline),
                    recognize=job.document_type == "synthetic_passport",
                )
                time_left(deadline)
                return _processed(result)
        except SizeExceeded:
            return {"status": "rejected", "rejectionCode": "size_exceeded"}
        except InvalidDocument as error:
            return {"status": "rejected", "rejectionCode": error.code}
        except TimeoutError:
            return {"status": "failed", "failureCode": "timeout"}
        except StorageError:
            return {"status": "failed", "failureCode": "storage_unavailable"}
        except (ExtractionError, OSError):
            return {"status": "failed", "failureCode": "processor_unavailable"}


def _validate_download(path: Path, expected_bytes: int) -> str | None:
    size = path.stat().st_size
    if size > MAX_BYTES:
        return "size_exceeded"
    if size == 0:
        return "empty_pdf"
    with path.open("rb") as source:
        if source.read(5) != b"%PDF-":
            return "unsupported_type"
    if size != expected_bytes:
        return "corrupt_pdf"
    return None


def _processed(extraction: Extraction) -> Result:
    fields: list[RecognizedField] = []
    for field in extraction.fields:
        recognized: RecognizedField = {"key": field.key, "value": field.value}
        if field.confidence is not None:
            recognized["confidence"] = field.confidence
        fields.append(recognized)

    outcome: Literal["succeeded", "partial", "failed"] = "failed"
    if len(fields) == len(FIELD_KEYS):
        outcome = "succeeded"
    elif fields:
        outcome = "partial"
    return {
        "status": "processed",
        "ocrOutcome": outcome,
        "engineVersion": extraction.engine_version,
        "fields": fields,
    }
