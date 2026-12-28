import json
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import Mock
import jwt
from cryptography.hazmat.primitives.asymmetric import rsa
from device_login import Login, Rejected, RESOURCE
from bot import reply
from ingress_queue import Queue


class DeviceLoginTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name) / "bot.sqlite"
        self.origin = "https://taskcloud.test"
        self.clock = int(time.time())
        self.o = Login(self.path, "bot", self.origin, "client", "secret", lambda: self.clock)
        self.o.request = Mock()
        self.codes = {"device_code": "private-device", "user_code": "B234-C567",
                      "interval": 5, "expires_in": 300}

    def test_device_approval_and_refresh(self):
        key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        public = json.loads(jwt.algorithms.RSAAlgorithm.to_jwk(key.public_key()))
        keys = {"keys": [public | {"use": "sig", "alg": "RS256", "kid": "test"}]}

        def pair(user, refresh):
            claims = {"sub": user, "aud": RESOURCE, "iss": self.origin, "exp": int(time.time()) + 300,
                      "iat": int(time.time()), "client_id": "client", "scope": "core:read:write"}
            return {"token_type": "Bearer", "refresh_token": refresh,
                    "access_token": jwt.encode(claims, key, algorithm="RS256", headers={"kid": "test"})}

        self.o.request.side_effect = [self.codes, Rejected("authorization_pending"),
                                      Rejected("slow_down"), pair("account", "private-refresh"), keys,
                                      pair("account", "new-refresh"), keys]
        text = self.o.begin(1)
        self.assertIn(self.codes["user_code"], text)
        self.assertNotIn("private-device", text)
        self.assertEqual(self.o.due(), [])
        self.clock += 5
        self.assertEqual(self.o.due(), [1])
        self.assertIsNone(self.o.poll(1))
        self.clock += 5
        self.assertIsNone(self.o.poll(1))
        self.assertEqual(self.o.load(1)["interval"], 10)
        self.clock += 10
        self.assertIn("/projects", self.o.poll(1))
        self.assertEqual(self.o.session(2), {})
        self.assertEqual(self.o.session(1)["resource_subject"], "account")
        self.assertNotIn(b"private-refresh", self.path.read_bytes())
        self.clock += 300
        self.assertEqual(self.o.session(1)["refresh"], "new-refresh")
        self.o.request.side_effect = [keys]
        with self.assertRaises(Rejected):
            self.o.store_pair(1, pair("other", "x"), "account")

    def test_denial_expiry_and_logout(self):
        self.o.request.side_effect = [self.codes, Rejected("access_denied"), self.codes, self.codes]
        self.o.begin(1)
        self.assertIn("/login", self.o.poll(1))
        self.assertEqual(self.o.load(1), {})
        self.o.begin(1)
        self.clock += 301
        self.assertIn("истёк", self.o.poll(1))
        self.o.begin(1)
        queue = Queue(self.path, "bot")
        queue.enqueue_update({"update_id": 1, "message": {"chat": {"type": "private", "id": 1},
                              "from": {"id": 1}, "text": "/logout"}})
        job = queue.claim()
        reply(job, queue.event(job), self.o, queue)
        self.assertEqual(self.o.load(1), {})
        self.assertIsNone(self.o.poll(1))
