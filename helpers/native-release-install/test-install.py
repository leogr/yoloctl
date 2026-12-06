"""Exercise the compiled installer over fixture HTTPS, with an isolated home."""
import gzip
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import os
from pathlib import Path
import platform
import ssl
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import unittest


def archive(kind=tarfile.REGTYPE, name="antigravity"):
    result = io.BytesIO()
    with tarfile.open(fileobj=result, mode="w:gz") as tar:
        body = b"fixture executable"
        member = tarfile.TarInfo(name)
        member.type = kind
        if kind == tarfile.REGTYPE:
            member.size = len(body)
        else:
            member.linkname = "unrelated"
        tar.addfile(member, io.BytesIO(body))
    return result.getvalue()


class InstallerTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        home = Path(temp.name)
        ca, ca_key = home / "ca.pem", home / "ca.key"
        cert, key, csr = home / "server.pem", home / "server.key", home / "server.csr"
        extensions = home / "server.extensions"
        extensions.write_text("subjectAltName=IP:127.0.0.1\nbasicConstraints=critical,CA:FALSE\n"
                              "extendedKeyUsage=serverAuth\n")
        for args in [
            ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=Installer test CA",
             "-addext", "basicConstraints=critical,CA:TRUE", "-keyout", ca_key, "-out", ca, "-days", "1"],
            ["req", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=127.0.0.1",
             "-keyout", key, "-out", csr],
            ["x509", "-req", "-in", csr, "-CA", ca, "-CAkey", ca_key, "-set_serial", "1",
             "-out", cert, "-days", "1", "-extfile", extensions],
        ]:
            subprocess.run(["openssl", *args], check=True, capture_output=True)
        self.binary = home / "bin" / "agy"
        self.metadata = self.binary.with_suffix(".json")
        self.env = dict(os.environ, SSL_CERT_FILE=str(ca), NO_PROXY="127.0.0.1", no_proxy="127.0.0.1")
        self.payload = archive()
        self.digest = None
        self.compressed = False
        self.foreign = False
        self.redirect = False
        self.delay = False
        self.order = []
        self.arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
        fixture = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, fmt, *args):
                pass

            def do_GET(self):
                body, location = fixture.response(self.path)
                self.send_response(302 if location else 200)
                if location:
                    self.send_header("Location", location)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(cert, key)
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        self.addCleanup(server.server_close)
        self.url = f"https://127.0.0.1:{server.server_port}"
        self.worker = threading.Thread(target=server.serve_forever)
        self.worker.start()
        self.addCleanup(self.worker.join)
        self.addCleanup(server.shutdown)

    def response(self, path):
        if path == f"/manifest-{self.arch}.json":
            self.order.append("manifest")
            body = json.dumps({
                "version": "1.2.3-beta",
                "url": self.url + ("/foreign" if self.foreign else "/dist/release"),
                "sha512": self.digest or hashlib.sha512(self.payload).hexdigest(),
            }).encode()
            return (gzip.compress(body) if self.compressed else body), None
        if path == "/dist/release":
            self.order.append("artifact")
            if self.redirect:
                return b"", self.url + "/foreign"
            if self.delay:
                time.sleep(0.1)
            self.order.append("artifact-ready")
        return self.payload, None

    def command(self):
        release = {"manifest_base": self.url + "/manifest-",
                   "artifact_base": self.url + "/dist/",
                   "binary": str(self.binary), "member": "antigravity"}
        return [INSTALLER, json.dumps(release)]

    def test_compressed_manifest_and_native_publication(self):
        self.compressed = True
        result = subprocess.run(self.command(), env=self.env, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        self.assertEqual(result.stdout, b"1.2.3-beta\n")
        self.assertEqual(self.binary.read_bytes(), b"fixture executable")
        self.assertEqual(self.binary.stat().st_mode & 0o777, 0o755)
        self.assertEqual(json.loads(self.metadata.read_text()),
                         {"version": "1.2.3-beta", "sha512": hashlib.sha512(self.payload).hexdigest()})
        self.assertEqual(list(self.binary.parent.glob(".install-*")), [])

    def test_invalid_releases_preserve_previous_bytes(self):
        self.binary.parent.mkdir()
        self.binary.write_bytes(b"old executable")
        self.metadata.write_bytes(b"old metadata")
        for field, value, diagnostic in [
            ("foreign", True, b"artifact URL outside distribution"),
            ("redirect", True, b"artifact redirect outside distribution"),
            ("digest", "0" * 128, b"SHA512 mismatch"),
            ("payload", archive(tarfile.SYMTYPE), b"invalid native binary archive member"),
            ("payload", archive(name="unrelated"), b"invalid native binary archive member"),
        ]:
            with self.subTest(diagnostic=diagnostic):
                before = getattr(self, field)
                setattr(self, field, value)
                try:
                    result = subprocess.run(self.command(), env=self.env, capture_output=True)
                finally:
                    setattr(self, field, before)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(diagnostic, result.stderr)
                self.assertEqual(self.binary.read_bytes(), b"old executable")
                self.assertEqual(self.metadata.read_bytes(), b"old metadata")
                self.assertEqual(list(self.binary.parent.glob(".install-*")), [])

    def test_concurrent_updates_serialize_before_fetch(self):
        self.delay = True
        with subprocess.Popen(self.command(), env=self.env, stdout=subprocess.PIPE) as first, \
             subprocess.Popen(self.command(), env=self.env, stdout=subprocess.PIPE) as second:
            self.assertEqual(first.communicate()[0], b"1.2.3-beta\n")
            self.assertEqual(second.communicate()[0], b"1.2.3-beta\n")
            self.assertEqual((first.returncode, second.returncode), (0, 0))
        self.assertEqual(self.order, ["manifest", "artifact", "artifact-ready"] * 2)


if __name__ == "__main__":
    INSTALLER = sys.argv.pop(1)
    unittest.main()
