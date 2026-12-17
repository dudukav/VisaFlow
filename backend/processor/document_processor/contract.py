"""Private Document Processor DTOs v1, defined in api/processor/openapi.yaml."""

import json
import re
from dataclasses import dataclass
from typing import Literal, NotRequired, TypedDict
from uuid import UUID

MAX_BYTES = 15 * 1024 * 1024
PDF_CONTENT_TYPE = "application/pdf"
DOCUMENT_TYPES = {
    "visa_application_form",
    "employment_certificate",
    "bank_statement",
    "synthetic_passport",
}
JOB_KEYS = {
    "version",
    "jobId",
    "documentId",
    "objectKey",
    "documentType",
    "contentType",
    "sizeBytes",
}
OBJECT_KEY = re.compile(r"documents/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\.pdf")


class InvalidJob(ValueError):
    """The queue payload is invalid and should be discarded or dead-lettered."""


def parse_uuid(value: object) -> str:
    if not isinstance(value, str):
        raise InvalidJob("invalid job identifier")
    try:
        normalized = str(UUID(value))
    except ValueError:
        raise InvalidJob("invalid job identifier") from None
    if value.lower() != normalized:
        raise InvalidJob("invalid job identifier")
    return normalized


@dataclass(frozen=True)
class Job:
    job_id: str
    document_id: str
    object_key: str
    document_type: str
    size_bytes: int

    @classmethod
    def from_payload(cls, payload: object) -> "Job":
        if not isinstance(payload, dict) or payload.keys() != JOB_KEYS:
            raise InvalidJob("invalid processing job fields")

        version = payload["version"]
        if type(version) is not int or version != 1:
            raise InvalidJob("unsupported processing job version")
        object_key = payload["objectKey"]
        if not isinstance(object_key, str) or not OBJECT_KEY.fullmatch(object_key):
            raise InvalidJob("invalid object key")
        document_type = payload["documentType"]
        if not isinstance(document_type, str) or document_type not in DOCUMENT_TYPES:
            raise InvalidJob("unsupported document type")
        if payload["contentType"] != PDF_CONTENT_TYPE:
            raise InvalidJob("unsupported declared content type")
        size_bytes = payload["sizeBytes"]
        if type(size_bytes) is not int or not 1 <= size_bytes <= MAX_BYTES:
            raise InvalidJob("invalid declared object size")
        return cls(
            parse_uuid(payload["jobId"]),
            parse_uuid(payload["documentId"]),
            object_key,
            document_type,
            size_bytes,
        )

    def encode_callback(self, result: "Result") -> bytes:
        return json.dumps(
            {
                "version": 1,
                "jobId": self.job_id,
                "documentId": self.document_id,
                "result": result,
            },
            allow_nan=False,
            ensure_ascii=False,
            separators=(",", ":"),
        ).encode("utf-8")


class RecognizedField(TypedDict):
    key: str
    value: str
    confidence: NotRequired[float]


class Started(TypedDict):
    status: Literal["started"]


class Processed(TypedDict):
    status: Literal["processed"]
    ocrOutcome: Literal["succeeded", "partial", "failed"]
    engineVersion: str
    fields: list[RecognizedField]


class Rejected(TypedDict):
    status: Literal["rejected"]
    rejectionCode: str


class Failed(TypedDict):
    status: Literal["failed"]
    failureCode: Literal["timeout", "storage_unavailable", "processor_unavailable"]


Result = Started | Processed | Rejected | Failed
