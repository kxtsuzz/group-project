"""Private TaskCloud login per bot and Telegram sender, with encrypted local state."""
import base64
import hashlib
import json
import secrets
import sqlite3
import time
from contextlib import closing
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import build_opener, ProxyHandler, Request

import jwt
import win32crypt

from catalog_adapter import NoRedirect, endpoint

RESOURCE = "urn:core:internal"
DEVICE = "urn:ietf:params:oauth:grant-type:device_code"


class Rejected(Exception):
    pass


class Login:
    resource = RESOURCE
    display_name = "TaskCloud Telegram"

    def __init__(self, path, namespace, origin, client, secret, now=time.time):
        endpoint(origin)
        if not origin.startswith("https://"):
            raise ValueError("HTTPS required")
        self.path, self.origin, self.client = path, origin.rstrip("/"), client
        self.secret, self.now = secret, now
        self.ns = f"{namespace}:{self.origin}:{client}"
        self.opener = build_opener(ProxyHandler({}), NoRedirect())
        with closing(self.db()) as db:
            db.execute("""CREATE TABLE IF NOT EXISTS links(
                ns TEXT, actor INTEGER, due REAL, payload BLOB,
                PRIMARY KEY(ns,actor))""")

    def db(self):
        return sqlite3.connect(self.path, isolation_level=None, timeout=8)

    def save(self, actor, data, due=None):
        entropy = f"{self.ns}:{actor}".encode()
        blob = win32crypt.CryptProtectData(json.dumps(data).encode(), None, entropy, None, None, 1)
        with closing(self.db()) as db:
            db.execute("INSERT OR REPLACE INTO links VALUES(?,?,?,?)", (self.ns, actor, due, blob))

    def load(self, actor):
        with closing(self.db()) as db:
            row = db.execute("SELECT payload FROM links WHERE ns=? AND actor=?", (self.ns, actor)).fetchone()
        if not row:
            return {}
        entropy = f"{self.ns}:{actor}".encode()
        return json.loads(win32crypt.CryptUnprotectData(row[0], entropy, None, None, 1)[1])

    def due(self):
        with closing(self.db()) as db:
            return [r[0] for r in db.execute(
                "SELECT actor FROM links WHERE ns=? AND due<=? ORDER BY due LIMIT 20", (self.ns, self.now()))]

    def request(self, route, **fields):
        body = None
        if fields:
            body = urlencode(dict(fields, client_id=self.client, client_secret=self.secret,
                                  resource=self.resource)).encode()
        req = Request(self.origin + route, data=body)
        if body:
            req.add_header("Content-Type", "application/x-www-form-urlencoded")
        try:
            with self.opener.open(req, timeout=9) as res:
                return json.loads(res.read(262144))
        except HTTPError as exc:
            with exc:
                if exc.code in (400, 401, 403):
                    raise Rejected(json.loads(exc.read(4096)).get("error", "access_denied")) from None
                raise OSError("TaskCloud unavailable") from None

    def begin(self, actor):
        verifier = secrets.token_urlsafe(32)
        challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).decode().rstrip("=")
        data = self.request("/oauth2/device/authorize", scope="core:read:write",
                            code_challenge_method="S256", code_challenge=challenge)
        interval = max(5, data["interval"])
        self.save(actor, {"device": data["device_code"], "verifier": verifier, "interval": interval,
                          "expires": self.now() + data["expires_in"]}, self.now() + interval)
        return (f"Код входа в TaskCloud\n\n{data['user_code']}\n\n"
                "На компьютере открой профиль TaskCloud → «Ввести код устройства». "
                f"Проверь название «{self.display_name}» и подтверди вход.\n"
                f"{self.origin}/login/device\n\nКод действует 5 минут. Не пересылай его.")

    def store_pair(self, actor, data, subject=None):
        if data.get("token_type") != "Bearer" or not data.get("refresh_token"):
            raise Rejected("invalid_token")
        token = data["access_token"]
        kid = jwt.get_unverified_header(token)["kid"]
        keys = [k for k in self.request("/oauth2/jwks")["keys"]
                if k["kid"] == kid and k["alg"] == "RS256" and k["use"] == "sig" and k["kty"] == "RSA"]
        if len(keys) != 1:
            raise Rejected("invalid_key")
        claims = jwt.decode(token, jwt.PyJWK.from_dict(keys[0]).key, algorithms=["RS256"],
                            issuer=self.origin, audience=self.resource,
                            options={"require": ["sub", "exp", "iat", "client_id", "scope"]})
        if (not claims["sub"] or claims["client_id"] != self.client or claims["scope"] != "core:read:write"
                or subject is not None and claims["sub"] != subject):
            raise Rejected("invalid_token")
        linked_at = self.load(actor).get("linked_at", 0) if subject else int(self.now()*1000)
        state = {"access_token": token, "refresh": data["refresh_token"], "linked_at":linked_at,
                 "resource_subject": claims["sub"], "expires": claims["exp"]}
        self.save(actor, state)
        return state

    def poll(self, actor):
        state = self.load(actor)
        if "device" not in state:
            return
        if self.now() >= state["expires"]:
            self.save(actor, {})
            return "Код истёк. Запросить новый — /login"
        try:
            pair = self.request("/oauth2/token", grant_type=DEVICE, device_code=state["device"],
                                code_verifier=state["verifier"])
            self.store_pair(actor, pair)
            return "Аккаунт TaskCloud привязан. Открыть проекты — /projects"
        except Rejected as exc:
            if str(exc) in ("authorization_pending", "slow_down"):
                if str(exc) == "slow_down":
                    state["interval"] += 5
                self.save(actor, state, self.now() + state["interval"])
                return
            self.save(actor, {})
            return "Вход отклонён или код истёк. Новый код — /login"

    def session(self, actor, margin=15):
        state = self.load(actor)
        if not state.get("access_token"):
            return {}
        if state["expires"] > self.now() + margin:
            return state
        try:
            pair = self.request("/oauth2/token", grant_type="refresh_token", refresh_token=state["refresh"])
            return self.store_pair(actor, pair, state["resource_subject"])
        except Rejected:
            self.save(actor, {})
            return {}
