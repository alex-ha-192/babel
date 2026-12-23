"""A small stateful stand-in for the Babel server, for the end-to-end test.

Every sync request is appended to <dir>/babel.requests (one JSON object per
line). The test hands it changes to send down by writing <dir>/push.json.
"""

import hashlib
import json
import os
import pathlib
import uuid

HERE = pathlib.Path(__file__).resolve().parent
BOOKS = HERE.parent.parent / "testdata" / "xpointer" / "books"
TOKEN = "bbl_" + "T" * 43
PASSWORD = "correct horse battery"
DEVICE_ID = "000000d2-0000-4000-8000-0000000000d2"

FILES = {
    "00000001-0000-4000-8000-000000000001": ("The Long Paragraphs", "A. Writer", "single.epub"),
    "00000002-0000-4000-8000-000000000002": ('Quotes"]]os.execute("x")--/../$(reboot)', "N. O. Body", "kepub.kepub.epub"),
}
EXTRA = [("The Moonstone", "Wilkie Collins"), ("Dracula", "Bram Stoker"), ("Middlemarch", "George Eliot"),
         ("The Odyssey", "Homer"), ("The Blazing World", "Margaret Cavendish"), ("Walden", "Henry David Thoreau")]


def catalogue():
    books = []
    for i, (book_id, (title, author, name)) in enumerate(FILES.items()):
        data = (BOOKS / name).read_bytes()
        books.append(book(book_id, title, author, f"2027-01-05T09:0{9 - i}:00.000Z",
                          hashlib.sha256(data).hexdigest(), len(data)))
    for i, (title, author) in enumerate(EXTRA):
        books.append(book(f"000000{i + 16:02x}-0000-4000-8000-000000000000", title, author,
                          f"2027-01-04T09:{50 - i}:00.000Z", "a" * 64, 1000))
    return books


def book(book_id, title, author, added, sha, size):
    return {"id": book_id, "deleted": False, "state": "ready", "title": title, "authors": [author],
            "sort_title": title.lower(), "year": 1868, "language": "en",
            "description": "A yellow diamond is left to a young woman. By morning it has gone.",
            "isbn": None, "added_at": added, "cover_version": 1,
            "file": {"sha256": sha, "size": size, "format": "epub"}}


class Babel:
    def __init__(self, directory):
        self.dir = directory
        self.cursor = 0
        self.connected = False

    def handle(self, method, path, headers, body, reply):
        def send(status, data, content_type="application/json"):
            if not isinstance(data, bytes):
                data = json.dumps(data).encode()
            reply(status, data, ["Content-Type: " + content_type])

        def fail(status, code):
            send(f"{status} x", {"error": {"code": code, "message": code}})

        path = path.split("?")[0]
        if method == "POST" and path == "/devices":
            request = json.loads(body)
            assert set(request) == {"username", "secret", "kind", "name", "client_version"}
            if request["secret"] != PASSWORD:
                return fail(401, "wrong_credentials")
            self.connected = True
            return send("201 Created", {"token": TOKEN, "device": {
                "id": DEVICE_ID, "kind": "kobo", "name": request["name"], "created_at": "2027-01-05T08:00:00.000Z",
                "last_seen_at": "2027-01-05T08:00:00.000Z", "scopes": ["library:read", "sync", "self"]}})
        if headers.get("authorization") != "Bearer " + TOKEN:
            return fail(401, "invalid_token")
        if os.path.exists(f"{self.dir}/removed"):
            return fail(401, "device_removed")
        if method == "DELETE" and path == "/devices/self":
            open(f"{self.dir}/disconnected", "w").close()
            return reply("204 No Content", b"", [])
        if method == "POST" and path == "/sync":
            return send("200 OK", self.sync(json.loads(body)))
        parts = path.strip("/").split("/")
        if method == "GET" and len(parts) == 3 and parts[2] == "file" and parts[1] in FILES:
            return send("200 OK", (BOOKS / FILES[parts[1]][2]).read_bytes(), "application/epub+zip")
        if method == "GET" and len(parts) == 4 and parts[2] == "cover":
            size = "list" if parts[3] == "kobo-list" else "detail"
            return send("200 OK", (HERE / "fixtures" / f"cover-{size}.jpg").read_bytes(), "image/jpeg")
        return fail(404, "not_found")

    def sync(self, request):
        assert set(request) == {"cursor", "client_now", "ops"}, request
        assert isinstance(request["ops"], list)
        with open(f"{self.dir}/babel.requests", "a") as f:
            f.write(json.dumps(request) + "\n")
        response = {"cursor": None, "more": False, "server_now": request["client_now"],
                    "results": [{"op_id": op["op_id"], "outcome": "applied"} for op in request["ops"]],
                    "settings": {"opds": False, "koreader_sync": True},
                    "books": catalogue() if request["cursor"] is None else [], "reading": [], "highlights": []}
        push = f"{self.dir}/push.json"
        if os.path.exists(push):
            with open(push) as f:
                response.update(json.load(f))
            os.remove(push)
        self.cursor += 1
        response["cursor"] = f"c{self.cursor}"
        return response


def new_id():
    return str(uuid.uuid4())
