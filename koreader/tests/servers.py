"""TLS servers for the KOReader plugin tests: good ones, bad ones and stalling ones.

Everything a server receives after the handshake is appended to <dir>/<name>.log,
so a test can prove that nothing at all reached a server it must not trust.
"""

import datetime
import hashlib
import json
import os
import socket
import ssl
import sys
import threading
import time
import warnings

from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.x509.oid import ExtendedKeyUsageOID, NameOID

import fake_babel

warnings.filterwarnings("ignore", category=DeprecationWarning)  # TLS 1.1 on purpose

DIR = sys.argv[1]
NOW = datetime.datetime.now(datetime.timezone.utc)
DAY = datetime.timedelta(days=1)
BOOK = bytes(range(256)) * 1200  # 300 KiB


def name(cn):
    return x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, cn)])


def make_ca(cn):
    key = ec.generate_private_key(ec.SECP256R1())
    cert = (
        x509.CertificateBuilder()
        .subject_name(name(cn)).issuer_name(name(cn))
        .public_key(key.public_key()).serial_number(x509.random_serial_number())
        .not_valid_before(NOW - 30 * DAY).not_valid_after(NOW + 30 * DAY)
        .add_extension(x509.BasicConstraints(ca=True, path_length=None), critical=True)
        .add_extension(x509.KeyUsage(False, False, False, False, False, True, True, False, False), critical=True)
        .add_extension(x509.SubjectKeyIdentifier.from_public_key(key.public_key()), critical=False)
        .sign(key, hashes.SHA256())
    )
    return cert, key


def make_leaf(label, ca, san=("localhost",), cn="localhost", start=-1, end=10):
    key = ec.generate_private_key(ec.SECP256R1())
    issuer_cert, issuer_key = ca if ca else (None, key)
    builder = (
        x509.CertificateBuilder()
        .subject_name(name(cn)).issuer_name(issuer_cert.subject if ca else name(cn))
        .public_key(key.public_key()).serial_number(x509.random_serial_number())
        .not_valid_before(NOW + start * DAY).not_valid_after(NOW + end * DAY)
        .add_extension(x509.BasicConstraints(ca=False, path_length=None), critical=True)
        .add_extension(x509.ExtendedKeyUsage([ExtendedKeyUsageOID.SERVER_AUTH]), critical=False)
        .add_extension(x509.AuthorityKeyIdentifier.from_issuer_public_key(issuer_key.public_key()), critical=False)
    )
    if san:
        builder = builder.add_extension(
            x509.SubjectAlternativeName([x509.DNSName(n) for n in san]), critical=False)
    cert = builder.sign(issuer_key, hashes.SHA256())
    certfile, keyfile = f"{DIR}/{label}.pem", f"{DIR}/{label}.key"
    with open(certfile, "wb") as f:
        f.write(cert.public_bytes(serialization.Encoding.PEM))
    with open(keyfile, "wb") as f:
        f.write(key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8,
                                  serialization.NoEncryption()))
    return certfile, keyfile


def log(server, data):
    with open(f"{DIR}/{server}.log", "ab") as f:
        f.write(data)


def reply(conn, status, body=b"", headers=(), length=True):
    head = [f"HTTP/1.1 {status}"] + list(headers)
    if length:
        head.append(f"Content-Length: {len(body)}")
    conn.sendall(("\r\n".join(head) + "\r\n\r\n").encode() + body)


def chunked(conn, parts, finish=True):
    conn.sendall(b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n")
    for part in parts:
        conn.sendall(f"{len(part):x}\r\n".encode() + part + b"\r\n")
    if finish:
        conn.sendall(b"0\r\n\r\n")


def respond(conn, path, number):
    """Returns False to close the connection."""
    ok = json.dumps({"ok": True, "n": number, "nothing": None}).encode()
    if path == "/ok":
        reply(conn, "200 OK", ok)
    elif path == "/then-close":  # closes without saying so, like an idle timeout
        reply(conn, "200 OK", ok)
        return False
    elif path == "/chunked":
        chunked(conn, [ok[:5], ok[5:]])
    elif path == "/chunked-cut":
        chunked(conn, [ok[:5]], finish=False)
        return False
    elif path == "/chunked-huge":
        conn.sendall(b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nffffffff\r\n")
    elif path == "/redirect":
        reply(conn, "302 Found", headers=[f"Location: https://localhost:{PORTS['other']}/stolen"])
    elif path == "/big":
        reply(conn, "200 OK", headers=["Content-Length: 5000000"], length=False)
    elif path == "/no-length":
        reply(conn, "200 OK", headers=["Connection: close"], length=False)
        conn.sendall(ok)
        return False
    elif path == "/two-lengths":
        reply(conn, "200 OK", ok, headers=["Content-Length: 3"])
    elif path == "/both-framings":
        reply(conn, "200 OK", ok, headers=["Transfer-Encoding: chunked"])
    elif path == "/long-header":
        reply(conn, "200 OK", ok, headers=["X-Long: " + "a" * 40000])
    elif path == "/bad-json":
        reply(conn, "200 OK", b"return os.execute('x')")
    elif path == "/removed":
        reply(conn, "401 Unauthorized", b'{"error":{"code":"device_removed","message":"gone"}}')
    elif path == "/busy":
        reply(conn, "503 Service Unavailable", b'{"error":{"code":"busy","message":"x"}}', ["Retry-After: 7"])
    elif path == "/stall-head":
        time.sleep(60)
        return False
    elif path == "/stall-mid-head":
        conn.sendall(b"HTTP/1.1 200 OK\r\nContent-")
        time.sleep(60)
        return False
    elif path == "/stall-body":
        conn.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nhalf")
        time.sleep(60)
        return False
    elif path == "/drip":
        for byte in b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n{}":
            time.sleep(0.2)
            conn.sendall(bytes([byte]))
    elif path == "/file/good":
        reply(conn, "200 OK", BOOK)
    elif path == "/file/chunked":
        chunked(conn, [BOOK[i:i + 7000] for i in range(0, len(BOOK), 7000)])
    elif path == "/file/corrupt":
        reply(conn, "200 OK", b"!" + BOOK[1:])
    elif path == "/file/short":
        chunked(conn, [BOOK[:1000]])
    elif path == "/file/cut":
        reply(conn, "200 OK", headers=[f"Content-Length: {len(BOOK)}"], length=False)
        conn.sendall(BOOK[:1000])
        return False
    elif path == "/file/endless":
        conn.sendall(b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n")
        while True:
            conn.sendall(b"10000\r\n" + b"x" * 65536 + b"\r\n")
    elif path == "/file/stall":
        reply(conn, "200 OK", headers=[f"Content-Length: {len(BOOK)}"], length=False)
        conn.sendall(BOOK[:1000])
        time.sleep(60)
        return False
    else:
        reply(conn, "404 Not Found", b'{"error":{"code":"not_found","message":"x"}}')
    return True


def serve_http(label, conn, app=None):
    buffered, number = b"", 0
    while True:
        while b"\r\n\r\n" not in buffered:
            data = conn.recv(65536)
            if not data:
                return
            log(label, data)
            buffered += data
        head, buffered = buffered.split(b"\r\n\r\n", 1)
        length = 0
        for line in head.split(b"\r\n")[1:]:
            key, _, value = line.partition(b":")
            if key.lower() == b"content-length":
                length = int(value)
        while len(buffered) < length:
            data = conn.recv(65536)
            if not data:
                return
            log(label, data)
            buffered += data
        body, buffered = buffered[:length], buffered[length:]
        number += 1
        method, path = head.split(b" ")[:2]
        path = path.decode().removeprefix("/api/v1")
        if app:
            headers = {}
            for line in head.decode().split("\r\n")[1:]:
                key, _, value = line.partition(":")
                headers[key.lower()] = value.strip()
            app.handle(method.decode(), path, headers, body,
                       lambda status, data, extra: reply(conn, status, data, extra))
        elif not respond(conn, path, number):
            return


def listen(handler):
    sock = socket.socket()
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    sock.bind(("127.0.0.1", 0))
    sock.listen(64)

    def accept():
        while True:
            client, _ = sock.accept()

            def run(c=client):
                try:
                    handler(c)
                except (OSError, ValueError):
                    pass
                finally:
                    c.close()

            threading.Thread(target=run, daemon=True).start()

    threading.Thread(target=accept, daemon=True).start()
    return sock.getsockname()[1]


def tls_server(label, certfile, keyfile, old=False, app=None):
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(certfile, keyfile)
    if old:
        context.set_ciphers("DEFAULT:@SECLEVEL=0")
        context.minimum_version = ssl.TLSVersion.TLSv1
        context.maximum_version = ssl.TLSVersion.TLSv1_1

    def handler(raw):
        with context.wrap_socket(raw, server_side=True) as conn:
            log(label + ".handshake", b".")
            serve_http(label, conn, app)

    return listen(handler)


def proxy(mode):
    def handler(client):
        request = b""
        while b"\r\n\r\n" not in request:
            data = client.recv(1)
            if not data:
                return
            request += data
        log("proxy-" + mode, request)
        if mode == "refuse":
            client.sendall(b"HTTP/1.1 403 Forbidden\r\n\r\n")
            return
        if mode == "stall":
            time.sleep(60)
            return
        if mode == "flood":
            client.sendall(b"HTTP/1.1 200 OK\r\nX: " + b"a" * 100000)
            return
        host, port = request.split(b" ")[1].decode().rsplit(":", 1)
        upstream = socket.create_connection((host, int(port)))
        client.sendall(b"HTTP/1.1 200 Connection established\r\n\r\n")

        def pump(source, target):
            try:
                while True:
                    data = source.recv(65536)
                    if not data:
                        break
                    target.sendall(data)
            except OSError:
                pass
            finally:
                try:
                    target.shutdown(socket.SHUT_WR)
                except OSError:
                    pass

        back = threading.Thread(target=pump, args=(upstream, client), daemon=True)
        back.start()
        pump(client, upstream)
        back.join()

    return listen(handler)


def silent(raw):
    time.sleep(60)


ca = make_ca("Babel test CA")
with open(f"{DIR}/ca.pem", "wb") as f:
    f.write(ca[0].public_bytes(serialization.Encoding.PEM))

PORTS = {}
PORTS["good"] = tls_server("good", *make_leaf("good", ca))
PORTS["other"] = tls_server("other", *make_leaf("other", ca))
PORTS["capitals"] = tls_server("capitals", *make_leaf("capitals", ca, san=("LOCALHOST",)))
PORTS["selfsigned"] = tls_server("selfsigned", *make_leaf("selfsigned", None))
PORTS["expired"] = tls_server("expired", *make_leaf("expired", ca, start=-20, end=-10))
PORTS["future"] = tls_server("future", *make_leaf("future", ca, start=5, end=10))
PORTS["wrongname"] = tls_server("wrongname", *make_leaf("wrongname", ca, san=("example.com",)))
PORTS["cnonly"] = tls_server("cnonly", *make_leaf("cnonly", ca, san=()))
PORTS["wildcard"] = tls_server("wildcard", *make_leaf("wildcard", ca, san=("*.localhost",)))
PORTS["wrongca"] = tls_server("wrongca", *make_leaf("wrongca", make_ca("Other CA")))
PORTS["tls11"] = tls_server("tls11", *make_leaf("tls11", ca), old=True)
PORTS["babel"] = tls_server("babel", *make_leaf("babel", ca), app=fake_babel.Babel(DIR))
PORTS["silent"] = listen(silent)
PORTS["proxy"] = proxy("good")
PORTS["proxy_refuse"] = proxy("refuse")
PORTS["proxy_stall"] = proxy("stall")
PORTS["proxy_flood"] = proxy("flood")


def control_tls11():
    """The TLS 1.1 refusal only means something if that server can speak TLS 1.1."""
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.load_verify_locations(f"{DIR}/ca.pem")
    context.set_ciphers("DEFAULT:@SECLEVEL=0")
    context.minimum_version = ssl.TLSVersion.TLSv1
    context.maximum_version = ssl.TLSVersion.TLSv1_1
    with socket.create_connection(("127.0.0.1", PORTS["tls11"])) as raw:
        with context.wrap_socket(raw, server_hostname="localhost") as conn:
            assert conn.version() == "TLSv1.1"


control_tls11()
time.sleep(0.2)
os.remove(f"{DIR}/tls11.handshake.log")

with open(f"{DIR}/book.sha256", "w") as f:
    f.write(hashlib.sha256(BOOK).hexdigest())
with open(f"{DIR}/ports.tmp", "w") as f:
    json.dump(PORTS, f)
os.rename(f"{DIR}/ports.tmp", f"{DIR}/ports.json")
threading.Event().wait()
