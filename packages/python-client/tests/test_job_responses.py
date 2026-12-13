import json
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

from evuedit_client import EvueditClient
from evuedit_client.client import EvueditJob


class FakeResponse:
    ok = True

    def __init__(self, body=None, content=b""):
        self.body = body
        self.content = content

    def json(self):
        return self.body

    def iter_content(self, chunk_size):
        yield self.content


class FakeSession:
    def __init__(self):
        self.calls = []

    def request(self, method, url, **kwargs):
        self.calls.append((method, url, kwargs))
        if url.endswith("/response"):
            return FakeResponse({
                "jobId": "job-42",
                "answer": "Extraction complete",
                "rawData": {"data": {"case_number": "CASE-42"}},
                "files": [{"name": "output.txt", "url": "https://host/v1/jobs/job-42/files/output.txt"}],
                "expiresAt": "2026-12-13T12:01:00Z",
            })
        return FakeResponse(content=b"file contents")

    def close(self):
        pass


class JobResponseTests(unittest.TestCase):
    def setUp(self):
        self.session = FakeSession()
        self.client = EvueditClient("https://evuedit.example", token="test-token", session=self.session)

    def tearDown(self):
        self.client.close()

    def test_client_fetches_json_response_with_bearer_auth(self):
        response = self.client.get_response("job-42")

        self.assertEqual(response["answer"], "Extraction complete")
        self.assertEqual(response["rawData"]["data"]["case_number"], "CASE-42")
        method, url, options = self.session.calls[0]
        self.assertEqual(method, "GET")
        self.assertEqual(url, "https://evuedit.example/v1/jobs/job-42/response")
        self.assertEqual(options["headers"]["Authorization"], "Bearer test-token")

    def test_client_downloads_individual_file_and_can_save_response_json(self):
        payload = self.client.download_file("job-42", "output.txt")
        self.assertEqual(payload, b"file contents")
        method, url, options = self.session.calls[0]
        self.assertEqual(method, "GET")
        self.assertEqual(url, "https://evuedit.example/v1/jobs/job-42/files/output.txt")
        self.assertTrue(options["stream"])

        with TemporaryDirectory() as directory:
            output_path = Path(directory) / "response.json"
            job = EvueditJob(self.client, {"id": "job-42"})
            saved = job.download_result(output_path)
            self.assertEqual(saved, str(output_path))
            self.assertEqual(json.loads(output_path.read_text(encoding="utf-8"))["answer"], "Extraction complete")


if __name__ == "__main__":
    unittest.main()
