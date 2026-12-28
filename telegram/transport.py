"""Telegram long polling. Only private, human-authored commands enter the inbox."""
import json
import re
import time
from urllib.error import HTTPError
from urllib.request import build_opener, ProxyHandler, Request

from catalog_adapter import NoRedirect


class TransportError(Exception):
    def __init__(self, status, delay=5):
        self.status = status
        self.delay = delay
        super().__init__(f"Telegram API: {status}")


class Telegram:
    def __init__(self, token):
        if not re.fullmatch(r"[0-9]{5,20}:[A-Za-z0-9_-]{25,100}", token):
            raise ValueError("Invalid Telegram configuration")
        self.base = "https://api.telegram.org/bot" + token + "/"
        self.opener = build_opener(ProxyHandler({}), NoRedirect())

    def call(self, method, **params):
        request = Request(self.base + method, data=json.dumps(params).encode(),
                          headers={"Content-Type": "application/json"})
        try:
            with self.opener.open(request, timeout=35) as response:
                data = json.loads(response.read(4 * 1024 * 1024))
            if not data.get("ok"):
                raise TransportError(data.get("error_code", 500))
            return data["result"]
        except HTTPError as exc:
            with exc:
                delay = 5
                if exc.code == 429:
                    try:
                        delay = int(json.loads(exc.read(4096))["parameters"]["retry_after"])
                    except (ValueError, KeyError, TypeError):
                        pass
                raise TransportError(exc.code, max(1, delay)) from None
        except (OSError, ValueError, KeyError) as exc:
            raise TransportError("network") from None

    def send(self, actor, text, rows=None):
        extra = {"reply_markup": {"inline_keyboard": rows}} if rows else {}
        self.call("sendMessage", chat_id=actor, text=text,
                  link_preview_options={"is_disabled": True}, protect_content=True, **extra)

    def poll(self, queue):
        offset = 0
        while True:
            try:
                for event in self.call("getUpdates", offset=offset, timeout=22,
                                       allowed_updates=["message", "callback_query"], limit=30):
                    accept(queue, event)
                    offset = event["update_id"] + 1
                    if "callback_query" in event:
                        try:
                            self.call("answerCallbackQuery", callback_query_id=event["callback_query"]["id"])
                        except TransportError:
                            pass
            except TransportError as exc:
                if exc.status in (401, 409):
                    raise
                time.sleep(exc.delay)


def accept(queue, event):
    if "callback_query" in event:
        cb = event["callback_query"]
        chat = (cb.get("message") or {}).get("chat") or {}
        sender = cb.get("from") or {}
        data = cb.get("data") or ""
        if (chat.get("type") == "private" and type(sender.get("id")) is int
                and sender["id"] > 0 and sender["id"] == chat.get("id")
                and not sender.get("is_bot") and re.fullmatch(r"nav:[A-Za-z0-9_-]{16}", data)):
            queue.enqueue_button(event["update_id"], sender["id"], data)
        return
    msg = event.get("message") or {}
    sender, chat = msg.get("from") or {}, msg.get("chat") or {}
    actor = sender.get("id")
    if (type(actor) is not int or actor <= 0 or sender.get("is_bot")
            or chat.get("type") != "private" or chat.get("id") != actor
            or "forward_origin" in msg or msg.get("via_bot")):
        return
    try:
        text = msg.get("text")
        if (isinstance(text, str) and 0 < len(text) <= 2200 and not text.lstrip().startswith("/")
                and queue.enqueue_title(event["update_id"], actor, text)):
            return
        queue.enqueue_update(event)
    except ValueError:
        # Do not log or persist arbitrary messages, including pasted credentials.
        queue.enqueue_update({"update_id": event["update_id"], "message": {
            "from": {"id": actor}, "chat": {"type": "private", "id": actor}, "text": "/help"}})
