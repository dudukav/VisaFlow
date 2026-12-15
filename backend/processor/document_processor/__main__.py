"""Consume one queued job with the local storage and callback harness."""

import argparse
import json
import sys
from pathlib import Path

from .contract import InvalidJob, Job
from .local import CallbackInbox, LocalStorage
from .worker import Worker

MAX_JOB_BYTES = 4096


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--storage-root", type=Path, required=True)
    parser.add_argument("--callbacks", type=Path, required=True)
    parser.add_argument("--timeout", type=float, default=30)
    parser.add_argument("job_json", type=Path)
    args = parser.parse_args()
    try:
        with args.job_json.open("rb") as stream:
            raw = stream.read(MAX_JOB_BYTES + 1)
        if len(raw) > MAX_JOB_BYTES:
            raise InvalidJob("oversized job payload")
        job = Job.from_payload(json.loads(raw))
    except (ValueError, OSError, RecursionError):
        print("Invalid or unreadable processing job.", file=sys.stderr)
        return 2

    try:
        inbox = CallbackInbox(args.callbacks, job)
        worker = Worker(
            storage=LocalStorage(args.storage_root), callback=inbox, timeout=args.timeout
        )
        if not inbox.has_final_result():
            worker.process(job)
    except ValueError:
        print("Invalid processing configuration.", file=sys.stderr)
        return 2
    except OSError:
        print("Processing callback could not be recorded. Retry the same job.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
