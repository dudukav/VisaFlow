"""Filesystem adapters for running jobs before the Core transport is available."""

import json
import os
import stat
from pathlib import Path
from tempfile import NamedTemporaryFile

from .contract import OBJECT_KEY, Job
from .worker import SizeExceeded, StorageError, time_left

CHUNK_BYTES = 64 * 1024


class LocalStorage:
    def __init__(self, root: Path) -> None:
        self.root = root

    def download(self, object_key: str, target: Path, *, max_bytes: int, deadline: float) -> None:
        if not OBJECT_KEY.fullmatch(object_key):
            raise StorageError("invalid object key")
        filename = object_key.removeprefix("documents/")
        try:
            directory = os.open(
                self.root / "documents", os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
            )
            try:
                descriptor = os.open(
                    filename, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory
                )
            finally:
                os.close(directory)

            with os.fdopen(descriptor, "rb") as source, target.open("xb") as output:
                info = os.fstat(source.fileno())
                if not stat.S_ISREG(info.st_mode):
                    raise StorageError("object is not a regular file")
                if info.st_size > max_bytes:
                    raise SizeExceeded
                remaining = max_bytes
                while True:
                    time_left(deadline)
                    chunk = source.read(min(CHUNK_BYTES, remaining + 1))
                    if not chunk:
                        break
                    remaining -= len(chunk)
                    if remaining < 0:
                        raise SizeExceeded
                    output.write(chunk)
        except (StorageError, TimeoutError):
            raise
        except OSError:
            raise StorageError("object download failed") from None


class CallbackInbox:
    """A local callback recipient with a durable first receipt for each phase."""

    def __init__(self, root: Path, job: Job) -> None:
        self.root = root
        self.root.mkdir(mode=0o700, parents=True, exist_ok=True)
        self.receipt_prefix = f"{job.job_id}-{job.document_id}"

    def has_final_result(self) -> bool:
        return self._receipt("final").is_file()

    def __call__(self, payload: bytes) -> None:
        status = json.loads(payload)["result"]["status"]
        target = self._receipt("started" if status == "started" else "final")
        # A concurrent reader sees an entire receipt, and the first callback wins.
        with NamedTemporaryFile(dir=self.root, prefix=".callback-") as staged:
            staged.write(payload + b"\n")
            staged.flush()
            os.fsync(staged.fileno())
            try:
                os.link(staged.name, target)
            except FileExistsError:
                pass

    def _receipt(self, phase: str) -> Path:
        return self.root / f"{self.receipt_prefix}.{phase}.json"
