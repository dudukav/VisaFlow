import json
import shutil
import subprocess
import sys
from pathlib import Path
from typing import cast

import pytest

from document_processor.contract import InvalidJob, Job
from document_processor.worker import CallbackDeliveryError, SizeExceeded, StorageError, Worker

PROCESSOR = Path(__file__).resolve().parents[1]
FIXTURES = Path(__file__).resolve().parents[3] / "api/fixtures/mvp1/passport"
PASSPORT = FIXTURES / "passport.pdf"
SCAN = PROCESSOR / "ocr_spike/cases/baseline__scan_300dpi.pdf"
JOB_ID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
DOCUMENT_ID = "11111111-1111-4111-8111-111111111111"
OBJECT_KEY = f"documents/{DOCUMENT_ID}.pdf"


def job_payload(size: int) -> dict[str, object]:
    return {
        "version": 1,
        "jobId": JOB_ID,
        "documentId": DOCUMENT_ID,
        "objectKey": OBJECT_KEY,
        "documentType": "synthetic_passport",
        "contentType": "application/pdf",
        "sizeBytes": size,
    }


def decoded(payload: bytes) -> dict[str, object]:
    return cast(dict[str, object], json.loads(payload))


class FixtureStorage:
    def __init__(self, data: bytes, error: Exception | None = None) -> None:
        self.data = data
        self.error = error
        self.requests: list[tuple[str, int]] = []

    def download(
        self,
        object_key: str,
        target: Path,
        *,
        max_bytes: int,
        deadline: float,
    ) -> None:
        self.requests.append((object_key, max_bytes))
        target.write_bytes(self.data)
        if self.error is not None:
            raise self.error


@pytest.mark.parametrize(
    ("field", "value"),
    [
        ("version", 2),
        ("version", True),
        ("jobId", "not-a-uuid"),
        ("documentId", 42),
        ("objectKey", "https://example.invalid/passport.pdf"),
        ("objectKey", f"documents/../{DOCUMENT_ID}.pdf"),
        ("objectKey", f"documents/{DOCUMENT_ID}.pdf?file=x"),
        ("documentType", "unknown"),
        ("contentType", "image/png"),
        ("sizeBytes", 0),
        ("sizeBytes", True),
        ("sizeBytes", 15_728_641),
        ("downloadUrl", "https://example.invalid/passport.pdf"),
        ("callbackUrl", "https://example.invalid/callback"),
    ],
)
def test_job_rejects_invalid_fields(field: str, value: object) -> None:
    payload = job_payload(1)
    payload[field] = value
    with pytest.raises(InvalidJob):
        Job.from_payload(payload)


def test_job_requires_all_frozen_fields() -> None:
    payload = job_payload(1)
    for field in payload:
        incomplete = payload.copy()
        del incomplete[field]
        with pytest.raises(InvalidJob):
            Job.from_payload(incomplete)


def test_worker_returns_contract_callbacks_and_cleans_temp_files(tmp_path: Path) -> None:
    source = PASSPORT.read_bytes()
    storage = FixtureStorage(source)
    payloads: list[bytes] = []
    worker = Worker(storage=storage, callback=payloads.append, timeout=10, temp_root=tmp_path)

    worker.process(Job.from_payload(job_payload(len(source))))

    assert [object_key for object_key, _ in storage.requests] == [OBJECT_KEY]
    assert len(payloads) == 2
    envelope = {"version": 1, "jobId": JOB_ID, "documentId": DOCUMENT_ID}
    assert decoded(payloads[0]) == {**envelope, "result": {"status": "started"}}
    expected_fields: dict[str, str] = json.loads(
        (FIXTURES / "expected-fields.json").read_text(encoding="utf-8")
    )
    final = decoded(payloads[1])
    assert set(final) == {*envelope, "result"}
    assert {field: final[field] for field in envelope} == envelope
    result = cast(dict[str, object], final["result"])
    assert set(result) == {"status", "ocrOutcome", "engineVersion", "fields"}
    assert result["status"] == "processed"
    assert result["ocrOutcome"] == "succeeded"
    engine_version = result["engineVersion"]
    assert isinstance(engine_version, str)
    assert 1 <= len(engine_version) <= 100
    fields = cast(list[dict[str, str]], result["fields"])
    assert len(fields) == len(expected_fields)
    assert {field["key"]: field["value"] for field in fields} == expected_fields
    assert all(set(field) == {"key", "value"} for field in fields)
    assert list(tmp_path.iterdir()) == []


@pytest.mark.parametrize(
    ("source", "expected"),
    [
        (b"<html>not a PDF</html>", {"status": "rejected", "rejectionCode": "unsupported_type"}),
        (b"%PDF-1.4\n", {"status": "rejected", "rejectionCode": "corrupt_pdf"}),
    ],
)
def test_worker_rejects_bad_pdf(tmp_path: Path, source: bytes, expected: dict[str, str]) -> None:
    payloads: list[bytes] = []
    worker = Worker(
        storage=FixtureStorage(source),
        callback=payloads.append,
        timeout=10,
        temp_root=tmp_path,
    )

    worker.process(Job.from_payload(job_payload(len(source))))

    assert decoded(payloads[-1])["result"] == expected
    assert list(tmp_path.iterdir()) == []


@pytest.mark.parametrize(
    ("error", "expected"),
    [
        (TimeoutError(), {"status": "failed", "failureCode": "timeout"}),
        (StorageError(), {"status": "failed", "failureCode": "storage_unavailable"}),
        (SizeExceeded(), {"status": "rejected", "rejectionCode": "size_exceeded"}),
    ],
)
def test_worker_cleans_partial_download(
    tmp_path: Path, error: Exception, expected: dict[str, str]
) -> None:
    payloads: list[bytes] = []
    worker = Worker(
        storage=FixtureStorage(b"partially downloaded", error),
        callback=payloads.append,
        timeout=10,
        temp_root=tmp_path,
    )

    worker.process(Job.from_payload(job_payload(30)))

    assert decoded(payloads[-1])["result"] == expected
    assert list(tmp_path.iterdir()) == []


def test_worker_retries_the_same_final_callback_without_downloading_again(tmp_path: Path) -> None:
    source = PASSPORT.read_bytes()
    storage = FixtureStorage(source)
    payloads: list[bytes] = []

    def receive_callback(payload: bytes) -> None:
        payloads.append(payload)
        if len(payloads) == 2:
            raise OSError("receiver applied result but did not acknowledge it")

    worker = Worker(storage=storage, callback=receive_callback, timeout=10, temp_root=tmp_path)
    worker.process(Job.from_payload(job_payload(len(source))))

    assert len(storage.requests) == 1
    assert len(payloads) == 3
    assert payloads[1] == payloads[2]
    assert list(tmp_path.iterdir()) == []


def test_worker_cleans_up_when_final_callback_retries_are_exhausted(tmp_path: Path) -> None:
    source = PASSPORT.read_bytes()
    storage = FixtureStorage(source)
    payloads: list[bytes] = []

    def receive_callback(payload: bytes) -> None:
        payloads.append(payload)
        if len(payloads) > 1:
            raise OSError("receiver unavailable")

    worker = Worker(storage=storage, callback=receive_callback, timeout=10, temp_root=tmp_path)
    with pytest.raises(CallbackDeliveryError):
        worker.process(Job.from_payload(job_payload(len(source))))

    assert len(storage.requests) == 1
    assert len(payloads) == 4
    assert len(set(payloads[1:])) == 1
    assert list(tmp_path.iterdir()) == []


def harness_job(tmp_path: Path, source: Path) -> tuple[list[str], Path, Path]:
    storage_root = tmp_path / "objects"
    callbacks = tmp_path / "callbacks"
    object_file = storage_root / OBJECT_KEY
    object_file.parent.mkdir(parents=True)
    shutil.copyfile(source, object_file)
    job_file = tmp_path / "job.json"
    job_file.write_text(json.dumps(job_payload(object_file.stat().st_size)), encoding="utf-8")
    command = [
        sys.executable,
        "-m",
        "document_processor",
        "--storage-root",
        str(storage_root),
        "--callbacks",
        str(callbacks),
        "--timeout",
        "10",
        str(job_file),
    ]
    return command, callbacks, object_file


def test_harness_persists_callbacks_and_can_replay_without_the_object(tmp_path: Path) -> None:
    command, callbacks, object_file = harness_job(tmp_path, PASSPORT)

    subprocess.run(command, cwd=PROCESSOR, check=True, capture_output=True, timeout=30)

    started = callbacks / f"{JOB_ID}-{DOCUMENT_ID}.started.json"
    final = callbacks / f"{JOB_ID}-{DOCUMENT_ID}.final.json"
    first_started = started.read_bytes()
    first_final = final.read_bytes()
    assert decoded(first_started)["result"] == {"status": "started"}
    assert cast(dict[str, object], decoded(first_final)["result"])["status"] == "processed"

    object_file.unlink()
    subprocess.run(command, cwd=PROCESSOR, check=True, capture_output=True, timeout=30)

    assert started.read_bytes() == first_started
    assert final.read_bytes() == first_final


@pytest.mark.skipif(
    shutil.which("tesseract") is None or shutil.which("pdftoppm") is None,
    reason="the scan fixture requires local Poppler and Tesseract binaries",
)
def test_harness_recognizes_scanned_passport_but_leaves_number_for_manual_entry(
    tmp_path: Path,
) -> None:
    command, callbacks, _ = harness_job(tmp_path, SCAN)

    subprocess.run(command, cwd=PROCESSOR, check=True, capture_output=True, timeout=30)

    final = callbacks / f"{JOB_ID}-{DOCUMENT_ID}.final.json"
    result = cast(dict[str, object], decoded(final.read_bytes())["result"])
    assert result["status"] == "processed"
    assert result["ocrOutcome"] == "partial"
    fields = cast(list[dict[str, object]], result["fields"])
    by_key = {field["key"]: field for field in fields}
    assert "documentNumber" not in by_key
    assert by_key["surname"]["value"] == "SYNTHETIC"
    assert by_key["expiresOn"]["value"] == "2032-12-31"
    for field in fields:
        confidence = field.get("confidence")
        assert isinstance(confidence, (int, float))
        assert 0.85 <= confidence <= 1


def test_harness_refuses_links_in_object_storage(tmp_path: Path) -> None:
    command, callbacks, object_file = harness_job(tmp_path, PASSPORT)
    object_file.unlink()
    object_file.symlink_to(PASSPORT)

    subprocess.run(command, cwd=PROCESSOR, check=True, capture_output=True, timeout=30)

    final = callbacks / f"{JOB_ID}-{DOCUMENT_ID}.final.json"
    assert decoded(final.read_bytes())["result"] == {
        "status": "failed",
        "failureCode": "storage_unavailable",
    }


def test_worker_returns_manual_entry_when_ocr_tools_are_unavailable(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    monkeypatch.setenv("PATH", str(tmp_path))
    source = SCAN.read_bytes()
    payloads: list[bytes] = []
    worker = Worker(
        storage=FixtureStorage(source), callback=payloads.append, timeout=10, temp_root=tmp_path
    )

    worker.process(Job.from_payload(job_payload(len(source))))

    assert decoded(payloads[-1])["result"] == {
        "status": "processed",
        "ocrOutcome": "failed",
        "engineVersion": "manual/1",
        "fields": [],
    }
    assert list(tmp_path.iterdir()) == []


def test_worker_cleans_render_files_when_processing_times_out(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    binaries = tmp_path / "bin"
    binaries.mkdir()
    tesseract = binaries / "tesseract"
    tesseract.write_text(f"#!{sys.executable}\nprint('tesseract 0.1')\n", encoding="utf-8")
    tesseract.chmod(0o700)
    render = binaries / "pdftoppm"
    render.write_text(
        f"#!{sys.executable}\n"
        "from pathlib import Path\n"
        "from time import sleep\n"
        "Path('page.png').write_bytes(b'temporary data')\n"
        "sleep(10)\n",
        encoding="utf-8",
    )
    render.chmod(0o700)
    monkeypatch.setenv("PATH", str(binaries))
    source = SCAN.read_bytes()
    payloads: list[bytes] = []
    worker = Worker(
        storage=FixtureStorage(source), callback=payloads.append, timeout=2, temp_root=tmp_path
    )

    worker.process(Job.from_payload(job_payload(len(source))))

    assert decoded(payloads[-1])["result"] == {"status": "failed", "failureCode": "timeout"}
    assert list(tmp_path.iterdir()) == [binaries]
