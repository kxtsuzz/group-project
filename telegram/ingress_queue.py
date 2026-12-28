"""Private durable command inbox. No Telegram transport, tokens, raw updates or replies."""
from contextlib import closing
from dataclasses import dataclass
import json
import hashlib
import sqlite3
import time
import uuid

from catalog_adapter import PROJECT, number
from update_adapter import RetryDelivery, handle_update


@dataclass(frozen=True)
class Job:
    seq: int
    update_id: int
    actor: int
    lease: str
    attempt: int


class Queue:
    def __init__(self,path,namespace,*,now=time.time,lease_seconds=60):
        if not str(path) or str(path)==":memory:" or not namespace or lease_seconds<=0:
            raise ValueError("persistent path, stable namespace and positive lease required")
        self.path,self.now,self.ttl=path,now,lease_seconds
        self.namespace=namespace
        self.ns=hashlib.sha256(namespace.encode()).hexdigest()
        with closing(self.open()) as db:
            db.execute("""CREATE TABLE IF NOT EXISTS incoming(
                seq INTEGER PRIMARY KEY, ns TEXT NOT NULL, uid INTEGER NOT NULL,
                actor INTEGER NOT NULL, phase TEXT NOT NULL DEFAULT 'ready',
                lease TEXT NOT NULL DEFAULT '', until REAL NOT NULL DEFAULT 0,
                attempts INTEGER NOT NULL DEFAULT 0, payload TEXT, fingerprint TEXT NOT NULL, UNIQUE(ns,uid))""")
            db.execute("CREATE INDEX IF NOT EXISTS incoming_actor ON incoming(ns,actor,seq)")
            db.execute("""CREATE TABLE IF NOT EXISTS menus(
                ns TEXT, actor INTEGER, subject TEXT, expires REAL, choices TEXT,
                PRIMARY KEY(ns,actor))""")

    def enqueue_button(self, uid, actor, data):
        return self._enqueue(uid, actor, json.dumps({"op":"/button","button":data}))

    def enqueue_title(self, uid, actor, text):
        with closing(self.open()) as db:
            # A redelivery can arrive after the draft has already been consumed.
            if db.execute("SELECT 1 FROM incoming WHERE ns=? AND uid=? AND actor=?",
                          (self.ns, uid, actor)).fetchone():
                return True
            row = db.execute("SELECT choices FROM menus WHERE ns=? AND actor=? AND expires>?",
                             (self.ns, actor, self.now())).fetchone()
        if not row:
            return False
        key = json.loads(row[0]).get("draft")
        if not key:
            return False
        self._enqueue(uid, actor, json.dumps({"op":"/title","button":key,"draft_text":text}))
        return True
    def open(self):
        db=sqlite3.connect(self.path,timeout=8,isolation_level=None)
        db.execute("PRAGMA synchronous=FULL")
        db.execute("PRAGMA secure_delete=ON")
        return db
    def enqueue_update(self,event):
        """Durably accept a private command before acknowledging upstream receipt."""
        if not isinstance(event,dict) or not isinstance(event.get("message"),dict):
            raise ValueError("unsupported update")
        m=event["message"]; sender=m.get("from") or {}; chat=m.get("chat") or {}
        actor=sender.get("id")
        if chat.get("type")!="private" or chat.get("id")!=actor or type(chat.get("id")) is not int:
            raise ValueError("private update required")
        text=m.get("text")
        if not isinstance(text,str) or len(text)>2200:
            raise ValueError("invalid message")
        first,_,desc=text.partition("\n")
        words=first.split(maxsplit=4)
        if not words:
            raise ValueError("missing command")
        cmd=words[0]
        needed={"/start":0,"/help":0,"/projects":0,"/boards":1,"/tasks":2,"/task":3,"/move":4,"/create":4}
        needed.update({"/admin":0,"/login":0,"/logout":0,"/status":0,"/edit":0})
        if len(words)==1 and cmd in ("/boards","/tasks","/task","/move","/create"):
            needed[cmd]=0
        if cmd not in needed or len(words)!=needed[cmd]+1 or (desc and cmd!="/create"):
            raise ValueError("unsupported command")
        fields={"op":cmd}
        if len(words)>1:
            if not PROJECT.fullmatch(words[1]): raise ValueError("invalid project ID")
            fields["project"]=words[1]
        if len(words)>2:
            if not number(words[2]): raise ValueError("invalid board")
            fields["board"]=words[2]
        if len(words)>3:
            if not number(words[3],0 if cmd=="/create" else 1): raise ValueError("invalid column or task")
            fields["column" if cmd=="/create" else "task"]=words[3]
        if cmd=="/move" and len(words)>1:
            if not number(words[4]): raise ValueError("invalid target")
            fields["column"]=words[4]
        if cmd=="/create" and len(words)>1:
            title=words[4].strip()
            if not 1<=len(title)<=120 or len(desc.strip())>1500: raise ValueError("invalid task")
            fields.update(title=title,description=desc.strip())
        return self._enqueue(event.get("update_id"),actor,json.dumps(fields,ensure_ascii=False,separators=(",",":")))

    def event(self,j):
        with closing(self.open()) as db:
            row=db.execute("SELECT payload FROM incoming WHERE ns=? AND seq=?",(self.ns,j.seq)).fetchone()
        if not row or row[0] is None: return None
        p=json.loads(row[0])
        parts=[p["op"]]+[p[k] for k in ("project","board","task","column","title") if k in p]
        text=" ".join(parts)
        if p.get("description"): text+="\n"+p["description"]
        return {"update_id":j.update_id,"button":p.get("button"),"draft_text":p.get("draft_text"),"message":{"chat":{"type":"private","id":j.actor},"from":{"id":j.actor},"text":text}}

    def enqueue(self,update_id,actor):
        return self._enqueue(update_id,actor,None)

    def _enqueue(self,update_id,actor,payload):
        """Call only after the trusted upstream durably retained the update itself."""
        if type(update_id) is not int or not 0<=update_id<2**63 or type(actor) is not int or not 0<actor<2**63:
            raise ValueError("expected numeric update and sender IDs")
        with closing(self.open()) as db:
            db.execute("BEGIN IMMEDIATE")
            fp=hashlib.sha256((payload or "").encode()).hexdigest()
            fresh=db.execute("INSERT OR IGNORE INTO incoming(ns,uid,actor,payload,fingerprint) VALUES(?,?,?,?,?)",
                             (self.ns,update_id,actor,payload,fp)).rowcount==1
            existing=db.execute("SELECT actor,fingerprint FROM incoming WHERE ns=? AND uid=?",(self.ns,update_id)).fetchone()
            if not existing or existing!=(actor,fp):
                raise ValueError("update identity conflict")
            db.commit()
            return fresh
    def claim(self):
        with closing(self.open()) as db:
            db.execute("BEGIN IMMEDIATE")
            now=self.now()
            row=db.execute("""SELECT q.seq,q.uid,q.actor,q.attempts FROM incoming q
              WHERE q.ns=? AND q.phase IN ('ready','running') AND q.until<=?
              AND NOT EXISTS(SELECT 1 FROM incoming p WHERE p.ns=q.ns AND p.actor=q.actor
                AND p.seq<q.seq AND p.phase NOT IN ('done','invalid'))
              ORDER BY q.seq LIMIT 1""",(self.ns,now)).fetchone()
            if row is None:
                db.commit()
                return None
            seq,uid,actor,n=row
            lease=uuid.uuid4().hex
            db.execute("UPDATE incoming SET phase='running',lease=?,until=?,attempts=attempts+1 WHERE seq=?",
                       (lease,now+self.ttl,seq))
            db.commit()
            return Job(seq,uid,actor,lease,n+1)
    def mark(self,j,phase,delay=0):
        if phase not in ("done","invalid","ready","manual"):
            raise ValueError("invalid queue state")
        with closing(self.open()) as db:
            return db.execute("""UPDATE incoming SET phase=?,until=?,payload=CASE WHEN ? IN ('done','invalid') THEN NULL ELSE payload END
                WHERE seq=? AND ns=? AND lease=? AND phase IN ('running','manual')""",
                (phase,self.now()+delay,phase,j.seq,self.ns,j.lease)).rowcount==1


def work_one(queue,resolve_update,origin,lookup_session,ledger_path):
    """Returns (update_id, phase, plain replies) or None. No background listener."""
    j=queue.claim()
    if j is None:
        return None
    manual=False
    try:
        event=queue.event(j)
        if event is None and resolve_update is not None:
            event=resolve_update(j.update_id)
        if event is None:
            raise RetryDelivery()
        msg=event.get("message") or {}
        if (event.get("update_id")!=j.update_id or (msg.get("from") or {}).get("id")!=j.actor
                or (msg.get("chat") or {}).get("id")!=j.actor or (msg.get("chat") or {}).get("type")!="private"):
            queue.mark(j,"invalid")
            return j.update_id,"invalid",[]
        # Unlike create, move has no remote delivery key. Never replay it blindly
        # after a crash/ambiguous result; keep subsequent commands for this chat queued.
        words=str(msg.get("text","")).split()
        manual=bool(words and words[0]=="/move")
        if manual and not queue.mark(j,"manual"):
            return j.update_id,"superseded",[]
        replies=handle_update(event,origin,lookup_session,ledger_path,queue.namespace,
                              now=queue.now,retry_transient=True)
        if not queue.mark(j,"done"):
            return j.update_id,"superseded",[]
        return j.update_id,"done",replies
    except (RetryDelivery,OSError,sqlite3.Error):
        if manual:
            return j.update_id,"manual",[]
        queue.mark(j,"ready",min(60,2**min(j.attempt,5)))
        return j.update_id,"retry",[]
