import io
import json
import unittest
import zipfile
from pathlib import Path
from tempfile import TemporaryDirectory

from evuedit_client.document_extraction import extract_structured_pages


class FakeJob:
    def __init__(self, job_id, filename, value):
        self.id = job_id
        self.filename = filename
        self.value = value

    def wait(self, *, poll_interval, timeout):
        return {"state": "succeeded"}

    def download_result(self):
        payload = {
            "data": {"case_number": self.value},
            "evidence": [{"path": "/case_number", "page": 1, "quote": self.value}],
        }
        buffer = io.BytesIO()
        with zipfile.ZipFile(buffer, "w") as archive:
            archive.writestr(self.filename, json.dumps(payload))
        return buffer.getvalue()

    def cancel(self):
        raise AssertionError("successful job should not be cancelled")


class FakeClient:
    def __init__(self):
        self.requests = []

    def submit_job(self, module, *, options):
        self.requests.append((module, options))
        index = len(self.requests)
        return FakeJob("job-{}".format(index), options["output"], "CASE-{}".format(index))


class StructuredDocumentExtractionTests(unittest.TestCase):
    def setUp(self):
        self.schema = {
            "type": "object",
            "properties": {"case_number": {"type": ["string", "null"]}},
            "required": ["case_number"],
            "additionalProperties": False,
        }
        self.pages = [
            {"page": 1, "text": "Case number CASE-123. Details follow. " * 120},
            {"page": 2, "text": "The case number appears again: CASE-123."},
        ]

    def test_full_schema_is_sent_for_each_bounded_chunk_and_results_merge(self):
        client = FakeClient()
        events = []
        with TemporaryDirectory() as checkpoint_dir:
            result = extract_structured_pages(
                client,
                self.pages,
                self.schema,
                max_tokens=8000,
                chunk_char_target=600,
                overlap_chars=100,
                prompt_char_limit=4096,
                checkpoint_dir=checkpoint_dir,
                on_progress=events.append,
            )

            self.assertGreater(len(client.requests), 1)
            serialized_schema = json.dumps(self.schema, ensure_ascii=False, separators=(",", ":"))
            for module, options in client.requests:
                self.assertEqual(module, "evuinference")
                self.assertEqual(options["capability"], "generate_text")
                self.assertEqual(options["max_tokens"], 8000)
                self.assertIn(serialized_schema, options["prompt"])
                self.assertLessEqual(len(options["prompt"]), 4096)

            self.assertEqual(result["data"]["case_number"], "CASE-1")
            self.assertTrue(result["needsReview"])
            self.assertEqual(result["conflicts"][0]["path"], "/case_number")
            self.assertEqual(len(result["chunks"]), len(client.requests))
            self.assertEqual(len(result["evidence"]), len(client.requests))
            self.assertEqual(sum(event["phase"] == "chunk_completed" for event in events), len(client.requests))
            self.assertEqual(len(list(Path(checkpoint_dir).glob("chunk-*.json"))), len(client.requests))

            request_count = len(client.requests)
            resumed = extract_structured_pages(
                client,
                self.pages,
                self.schema,
                chunk_char_target=600,
                overlap_chars=100,
                prompt_char_limit=4096,
                checkpoint_dir=checkpoint_dir,
            )
            self.assertEqual(len(client.requests), request_count)
            self.assertEqual(resumed["data"], result["data"])
            self.assertTrue(all(chunk.get("cached") for chunk in resumed["chunks"]))

    def test_rejects_schema_that_exceeds_the_prompt_budget(self):
        with self.assertRaisesRegex(ValueError, "schema and extraction instructions"):
            extract_structured_pages(
                FakeClient(),
                ["page text"],
                {"type": "object", "description": "x" * 4000},
                prompt_char_limit=100,
            )


if __name__ == "__main__":
    unittest.main()
