import json
import unittest
from unittest.mock import patch

from evuedit_client import EvueditClient


class FakeResponse:
    ok = True

    def __init__(self, body):
        self.body = body

    def json(self):
        return self.body


class FakeHTTPSession:
    def __init__(self):
        self.calls = []

    def request(self, method, url, **kwargs):
        self.calls.append((method, url, kwargs))
        return FakeResponse({"id": "customer-1", "token": "evu-created-user-token"})

    def close(self):
        pass


class FakeWebSocket:
    def __init__(self):
        self.sent = None
        self.closed = False

    def send(self, payload):
        self.sent = json.loads(payload)

    def recv(self):
        return json.dumps({
            "type": "plan.result",
            "requestId": self.sent["requestId"],
            "output": "ok",
        })

    def close(self):
        self.closed = True


class AdminDelegationTests(unittest.TestCase):
    def test_admin_creates_token_then_plans_on_behalf_of_that_user(self):
        http = FakeHTTPSession()
        client = EvueditClient(
            "https://evuedit.example",
            admin_token="server-admin-token",
            session=http,
        )
        socket = FakeWebSocket()

        issued = client.create_token(
            "customer-1", expires_in=3600, inference_daily_limit=250
        )
        method, url, options = http.calls[0]
        self.assertEqual(method, "POST")
        self.assertEqual(url, "https://evuedit.example/v1/admin/tokens")
        self.assertEqual(options["headers"]["Authorization"], "Bearer server-admin-token")
        self.assertEqual(options["json"], {
            "name": "customer-1",
            "expiresIn": 3600,
            "inferenceDailyLimit": 250,
        })

        with patch("evuedit_client.client.websocket.create_connection", return_value=socket) as connect:
            result = client.plan("create a thumbnail", user_token=issued["token"])

        self.assertEqual(result["output"], "ok")
        self.assertEqual(connect.call_args.args[0], "wss://evuedit.example/v1/agent")
        self.assertEqual(connect.call_args.kwargs["header"], ["Authorization: Bearer server-admin-token"])
        self.assertEqual(socket.sent["userToken"], issued["token"])
        self.assertTrue(socket.closed)
        client.close()

    def test_regular_client_cannot_delegate_to_another_user_token(self):
        client = EvueditClient(
            "https://evuedit.example",
            token="evu-own-user-token",
            session=FakeHTTPSession(),
        )
        with self.assertRaisesRegex(TypeError, "requires a client configured with admin_token"):
            client.plan("create a thumbnail", user_token="evu-other-user-token")
        client.close()


if __name__ == "__main__":
    unittest.main()
