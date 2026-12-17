"""Local recognition of the four fields in the synthetic passport fixture."""

import csv
import io
import json
import math
import os
import re
import signal
import subprocess
import sys
from collections import defaultdict
from dataclasses import asdict, dataclass
from datetime import date
from pathlib import Path
from tempfile import TemporaryDirectory

FIELD_KEYS = ("surname", "givenName", "documentNumber", "expiresOn")
LABELS = {key.casefold(): key for key in FIELD_KEYS}
MIN_CONFIDENCE = 0.85
MAX_FIELD_LENGTH = 1024
MANUAL_ENGINE = "manual/1"


class InvalidDocument(ValueError):
    def __init__(self, code: str) -> None:
        super().__init__(code)
        self.code = code


class ExtractionError(RuntimeError):
    pass


@dataclass(frozen=True)
class Field:
    key: str
    value: str
    confidence: float | None = None


@dataclass(frozen=True)
class Extraction:
    engine_version: str
    fields: tuple[Field, ...]


def extract_passport(path: Path, *, timeout: float, recognize: bool = True) -> Extraction:
    """Validate the PDF and optionally recognize it in a killable child process."""
    if not math.isfinite(timeout) or timeout <= 0:
        raise ValueError("timeout must be positive and finite")

    with TemporaryDirectory(prefix="ocr-", dir=path.parent) as temporary:
        # Local tools need PATH, but do not inherit storage or callback credentials.
        environment = {
            "PATH": os.environ.get("PATH", os.defpath),
            "HOME": temporary,
            "TMPDIR": temporary,
            "XDG_CACHE_HOME": temporary,
        }
        try:
            process = subprocess.Popen(
                [
                    sys.executable,
                    "-I",
                    "-B",
                    str(Path(__file__).resolve()),
                    str(path.resolve()),
                    "recognize" if recognize else "validate",
                ],
                cwd=temporary,
                env=environment,
                stdout=subprocess.PIPE,
                stderr=subprocess.DEVNULL,
                start_new_session=True,
            )
        except OSError:
            raise ExtractionError("cannot start local PDF processor") from None

        with process:
            try:
                output, _ = process.communicate(timeout=timeout)
            except BaseException as error:
                # Poppler and Tesseract share the child's process group.
                try:
                    os.killpg(process.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
                process.wait()
                if isinstance(error, subprocess.TimeoutExpired):
                    raise TimeoutError("PDF processing timed out") from None
                raise

    if process.returncode != 0:
        raise ExtractionError("local PDF processor failed")
    try:
        result = json.loads(output)
    except ValueError:
        raise ExtractionError("invalid local PDF processor response") from None
    if "rejection" in result:
        raise InvalidDocument(result["rejection"])
    return Extraction(result["engine_version"], tuple(Field(**field) for field in result["fields"]))


def _read_first_page(path: Path, *, recognize: bool) -> tuple[str, str]:
    import pypdf
    from pypdf.errors import EmptyFileError, PyPdfError

    with path.open("rb") as source:
        try:
            document = pypdf.PdfReader(source, strict=True)
            if document.is_encrypted:
                raise InvalidDocument("encrypted_pdf")
            if not re.fullmatch(r"%PDF-(?:1\.[0-7]|2\.0)", document.pdf_header):
                raise InvalidDocument("unsupported_pdf")
            if not document.pages:
                raise InvalidDocument("empty_pdf")
            page = document.pages[0]
            for dimension in (page.mediabox.width, page.mediabox.height):
                if not math.isfinite(dimension) or dimension <= 0:
                    raise InvalidDocument("unsupported_pdf")
        except InvalidDocument:
            raise
        except EmptyFileError:
            raise InvalidDocument("empty_pdf") from None
        except NotImplementedError:
            raise InvalidDocument("unsupported_pdf") from None
        except (PyPdfError, ValueError, TypeError, LookupError, OverflowError, RecursionError):
            raise InvalidDocument("corrupt_pdf") from None

        text = ""
        if recognize:
            try:
                text = page.extract_text()
            except (PyPdfError, ValueError, TypeError, LookupError, NotImplementedError):
                # A valid page can have a text layer that pypdf cannot decode.
                pass
        return text, f"pypdf/{pypdf.__version__}"


def _valid_value(key: str, value: str) -> bool:
    if not value or len(value) > MAX_FIELD_LENGTH or not value.isprintable():
        return False
    if key != "expiresOn":
        return True
    if not re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}", value):
        return False
    try:
        date.fromisoformat(value)
    except ValueError:
        return False
    return True


def _parse_fields(lines: list[list[tuple[str, float | None]]]) -> dict[str, Field]:
    fields = {}
    for words in lines:
        for index, (word, confidence) in enumerate(words):
            label_end, colon, value_start = word.partition(":")
            if not colon:
                continue
            label = "".join(text for text, _ in words[:index]) + label_end
            key = LABELS.get(label.casefold())
            if key is not None and key not in fields:
                value_words = words[index + 1 :]
                if value_start:
                    value_words = [(value_start, confidence), *value_words]
                value = " ".join(" ".join(text for text, _ in value_words).split())
                if _valid_value(key, value):
                    scores = [score for _, score in value_words if score is not None]
                    fields[key] = Field(key, value, min(scores) if scores else None)
            break
    return fields


def _local_command(command: list[str], *, timeout: float) -> str:
    result = subprocess.run(
        command, capture_output=True, check=True, encoding="utf-8", timeout=timeout
    )
    return result.stdout


def _ocr_lines(path: Path) -> list[list[tuple[str, float | None]]]:
    _local_command(
        [
            "pdftoppm",
            "-f",
            "1",
            "-l",
            "1",
            "-singlefile",
            "-scale-to",
            "2500",
            "-q",
            "-png",
            str(path),
            "page",
        ],
        timeout=10,
    )
    result = _local_command(
        ["tesseract", "page.png", "stdout", "-l", "eng", "--oem", "1", "--psm", "6", "tsv"],
        timeout=15,
    )
    lines = defaultdict(list)
    for row in csv.DictReader(io.StringIO(result), delimiter="\t", quoting=csv.QUOTE_NONE):
        if row["level"] != "5" or not row["text"].strip():
            continue
        confidence = float(row["conf"])
        if 0 <= confidence <= 100:
            line_id = tuple(
                int(row[key]) for key in ("page_num", "block_num", "par_num", "line_num")
            )
            lines[line_id].append((int(row["word_num"]), row["text"].strip(), confidence / 100))
    return [
        [(word, confidence) for _, word, confidence in sorted(line)]
        for _, line in sorted(lines.items())
    ]


def _extract(path: Path, *, recognize: bool) -> Extraction:
    text, pypdf_version = _read_first_page(path, recognize=recognize)
    if not recognize:
        return Extraction(MANUAL_ENGINE, ())
    text_fields = _parse_fields(
        [[(word, None) for word in line.split()] for line in text.splitlines()]
    )
    if len(text_fields) == len(FIELD_KEYS):
        return Extraction(pypdf_version, tuple(text_fields[key] for key in FIELD_KEYS))

    engine_version = MANUAL_ENGINE
    try:
        version = _local_command(["tesseract", "--version"], timeout=3).splitlines()[0].split()
        engine_version = f"tesseract/{version[1]}"
        ocr_fields = _parse_fields(_ocr_lines(path))
    except (subprocess.SubprocessError, OSError, ValueError, LookupError):
        return Extraction(engine_version, ())

    # The spike benchmark showed frequent substitutions in the document number,
    # so scans leave it for manual entry even when OCR reports high confidence.
    fields = []
    for key in FIELD_KEYS:
        candidate = ocr_fields.get(key)
        if key == "documentNumber" or candidate is None:
            continue
        if candidate.confidence is not None and candidate.confidence >= MIN_CONFIDENCE:
            fields.append(candidate)
    return Extraction(engine_version, tuple(fields))


if __name__ == "__main__":
    try:
        payload = asdict(_extract(Path(sys.argv[1]), recognize=sys.argv[2] == "recognize"))
    except InvalidDocument as error:
        payload = {"rejection": error.code}
    print(json.dumps(payload))
