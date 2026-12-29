"""Catalog extracts in storage (D474): off by default, the local and the Supabase (S3-compatible) backends, the
manifest and SHA-256 checks before any byte is used, never an overwrite, pruning to the newest two. Standard library
only: the Supabase backend talks to an in-process stub server on the loopback that verifies every signature."""

import hashlib
import hmac
import json
import re
import threading
import unittest
import urllib.parse
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from tempfile import TemporaryDirectory

import catalog_storage
from catalog_storage import (EMPTY_SHA256, IntegrityError, LocalStorage, S3Storage, StorageError, build_manifest,
                             fetch, from_env, object_names, prune, publish, signed_headers)

KEY_ID = "test-access-key"
SECRET = "test-secret-not-real"
REGION = "eu-central-1"
BUCKET = "catalog-extracts"
REVISION = "a" * 40
AUTH = re.compile(r"AWS4-HMAC-SHA256 Credential=([^/]+)/(\d{8})/([a-z0-9-]+)/s3/aws4_request, "
                  r"SignedHeaders=([a-z0-9;-]+), Signature=([0-9a-f]{64})")


class StubS3(ThreadingHTTPServer):
    """Supabase Storage's S3 endpoint as far as the ETL uses it: PUT, GET, HEAD, DELETE of objects and
    ListObjectsV2 with a delimiter (one prefix per page, so pagination is exercised). Every request must carry a
    valid SigV4 signature for KEY_ID/SECRET over what the server received, and a PUT's signed payload hash must be
    its body's: else 403."""

    def __init__(self):
        super().__init__(("127.0.0.1", 0), StubHandler)
        self.objects: dict[str, bytes] = {}
        self.log: list[tuple[str, str]] = []
        self.redirect: tuple[int, str] | None = None  # (status, Location): answer every request with it

    @property
    def endpoint(self):
        return f"http://127.0.0.1:{self.server_address[1]}/storage/v1/s3"


class StubHandler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def _signed(self, body: bytes) -> bool:
        found = AUTH.fullmatch(self.headers.get("Authorization", ""))
        payload = self.headers.get("x-amz-content-sha256", "")
        if not found or found.group(1) != KEY_ID or found.group(3) != REGION:
            return False
        if self.command == "PUT" and payload != hashlib.sha256(body).hexdigest():
            return False
        names = found.group(4).split(";")
        given = {name: self.headers[name] for name in names if name not in ("host", "x-amz-date", "x-amz-content-sha256")}
        now = datetime.strptime(self.headers["x-amz-date"], "%Y%m%dT%H%M%SZ").replace(tzinfo=timezone.utc)
        expected = signed_headers(self.command, f"http://{self.headers['Host']}{self.path}", given, payload,
                                  region=REGION, access_key_id=KEY_ID, secret_access_key=SECRET, now=now)
        return hmac.compare_digest(expected["authorization"], self.headers["Authorization"])

    def _route(self):
        parts = urllib.parse.urlsplit(self.path)
        rest = parts.path.removeprefix("/storage/v1/s3/")
        bucket, _, key = rest.partition("/")
        return bucket, urllib.parse.unquote(key), dict(urllib.parse.parse_qsl(parts.query))

    def _reply(self, status: int, body: bytes = b"", content_type: str = "application/octet-stream"):
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Content-Type", content_type)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def _handle(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        bucket, key, query = self._route()
        self.server.log.append((self.command, key or "?" + query.get("prefix", "")))
        if self.server.redirect is not None:
            status, location = self.server.redirect
            self.send_response(status)
            self.send_header("Location", location)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return None
        if not self._signed(body) or bucket != BUCKET:
            return self._reply(403, b"<Error><Code>AccessDenied</Code></Error>", "application/xml")
        objects = self.server.objects
        if self.command == "PUT":
            objects[key] = body
            return self._reply(200)
        if self.command == "DELETE":
            objects.pop(key, None)
            return self._reply(204)
        if self.command == "HEAD":
            return self._reply(200 if key in objects else 404)
        if key:
            return self._reply(200, objects[key]) if key in objects else self._reply(404)
        prefix, start = query.get("prefix", ""), query.get("continuation-token", "")
        folders = sorted({prefix + name[len(prefix):].split("/", 1)[0] + "/" for name in objects
                          if name.startswith(prefix) and "/" in name[len(prefix):]})
        page = [folder for folder in folders if folder > start][:1]
        more = bool(page) and page[-1] != folders[-1]
        xml = ('<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">'
               + "".join(f"<CommonPrefixes><Prefix>{folder}</Prefix></CommonPrefixes>" for folder in page)
               + f"<IsTruncated>{'true' if more else 'false'}</IsTruncated>"
               + (f"<NextContinuationToken>{page[-1]}</NextContinuationToken>" if more else "")
               + "</ListBucketResult>")
        return self._reply(200, xml.encode(), "application/xml")

    do_PUT = do_GET = do_HEAD = do_DELETE = _handle


def extract(directory: Path, content: bytes = b"PAR1 fake parquet bytes PAR1", name="extract.parquet") -> Path:
    path = directory / name
    path.write_bytes(content)
    return path


def manifest_for(path: Path, revision=REVISION, created_at=None) -> dict:
    return build_manifest(path, provider="off", market="DE", revision=revision,
                          source=f"https://huggingface.co/datasets/openfoodfacts/product-database/resolve/{revision}/food.parquet",
                          source_sha256="b" * 64, rows=3, schema={"code": "VARCHAR", "countries_tags": "VARCHAR[]"},
                          tool_version="py-etl4:off:off2", created_at=created_at)


class ManifestKeyOrderTests(unittest.TestCase):
    """Regression: check_manifest reads a manifest as a mapping. Neither the order of its top-level keys nor the order
    of `schema`'s keys may matter (a JSON object is unordered; manifest_bytes sorts them, another writer may not), so
    the same manifest passes in every key order, and a wrong value fails in every key order. Only `columns`, a list,
    keeps an order: the file's."""

    def manifest(self, work: Path) -> dict:
        schema = {"code": "VARCHAR", "countries_tags": "VARCHAR[]", "categories_tags": "VARCHAR[]",
                  "brands": "VARCHAR"}  # the file's order, not alphabetical
        return build_manifest(extract(work), provider="off", market="DE", revision=REVISION, source="test",
                              source_sha256="b" * 64, rows=3, schema=schema, tool_version="test")

    @staticmethod
    def orderings(mapping: dict) -> list[list[str]]:
        keys = list(mapping)
        return [keys, keys[::-1], sorted(keys), sorted(keys, reverse=True), keys[3:] + keys[:3]]

    def texts(self, manifest: dict):
        """The manifest as JSON text in many key orders, never sorted by the serialiser."""
        for top in self.orderings(manifest):
            for inner in self.orderings(manifest["schema"]):
                reordered = {key: manifest[key] for key in top}
                reordered["schema"] = {key: manifest["schema"][key] for key in inner}
                yield top, inner, json.dumps(reordered)

    def test_every_key_order_passes_and_reads_the_same_manifest(self):
        with TemporaryDirectory() as work:
            manifest = self.manifest(Path(work))
            checked = 0
            for top, inner, text in self.texts(manifest):
                with self.subTest(top=top[:3], inner=inner):
                    parsed = json.loads(text)
                    self.assertEqual(list(parsed), top)  # the order really differs on the way in
                    result = catalog_storage.check_manifest(parsed, "off", "DE", REVISION, manifest["sha256"])
                    self.assertEqual(result, manifest)
                    self.assertEqual(result["columns"], ["code", "countries_tags", "categories_tags", "brands"])
                    self.assertEqual(catalog_storage.manifest_bytes(result), catalog_storage.manifest_bytes(manifest))
                    checked += 1
            self.assertEqual(checked, 25)

    def test_a_wrong_value_fails_in_every_key_order(self):
        with TemporaryDirectory() as work:
            manifest = self.manifest(Path(work))
            for change, message in (({"revision": "c" * 40}, "revision differ"), ({"rows": -1}, "size, rows"),
                                    ({"columns": ["code", "countries_tags", "categories_tags"]}, "size, rows")):
                for top, inner, text in self.texts({**manifest, **change}):
                    with self.subTest(change=change, top=top[:3], inner=inner), \
                            self.assertRaisesRegex(IntegrityError, message):
                        catalog_storage.check_manifest(json.loads(text), "off", "DE", REVISION, manifest["sha256"])


class SignatureTests(unittest.TestCase):
    def test_sigv4_matches_the_published_aws_example(self):
        # AWS Signature Version 4, "Example: GET Object" (S3 API reference), with its documented keys.
        headers = signed_headers("GET", "https://examplebucket.s3.amazonaws.com/test.txt", {"Range": "bytes=0-9"},
                                 EMPTY_SHA256, region="us-east-1", access_key_id="AKIAIOSFODNN7EXAMPLE",
                                 secret_access_key="wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
                                 now=datetime(2013, 5, 24, tzinfo=timezone.utc))
        self.assertEqual(headers["authorization"],
                         "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, "
                         "SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, "
                         "Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41")


class ConfigTests(unittest.TestCase):
    def test_off_by_default_and_when_off(self):
        self.assertIsNone(from_env({}))
        self.assertIsNone(from_env({"RYFT_ETL_STORAGE": "off"}))
        self.assertIsNone(from_env({"RYFT_ETL_STORAGE": ""}))

    def test_half_configurations_are_refused(self):
        creds = json.dumps({"access_key_id": KEY_ID, "secret_access_key": SECRET})
        base = {"RYFT_ETL_STORAGE": "supabase", "RYFT_ETL_STORAGE_REGION": REGION, "RYFT_ETL_STORAGE_CREDENTIALS": creds,
                "SUPABASE_PROJECT_REF": "abcdefghijklmnopqrst"}
        for env, message in (
                ({"RYFT_ETL_STORAGE": "s3"}, "off, local or supabase"),
                ({"RYFT_ETL_STORAGE": "local"}, "RYFT_ETL_STORAGE_DIR"),
                ({**base, "RYFT_ETL_STORAGE_CREDENTIALS": ""}, "access_key_id"),
                ({**base, "RYFT_ETL_STORAGE_CREDENTIALS": json.dumps({"access_key_id": KEY_ID})}, "access_key_id"),
                ({**base, "RYFT_ETL_STORAGE_REGION": ""}, "REGION"),
                ({**base, "SUPABASE_PROJECT_REF": ""}, "ENDPOINT"),
                ({**base, "RYFT_ETL_STORAGE_ENDPOINT": "http://storage.example.com/s3"}, "https"),
                ({**base, "RYFT_ETL_STORAGE_ENDPOINT": "https://user:pw@storage.example.com/s3"}, "https")):
            with self.subTest(env=env), self.assertRaisesRegex(StorageError, message) as caught:
                from_env(env)
            self.assertNotIn(SECRET, str(caught.exception))

    def test_supabase_endpoint_from_the_project_and_no_secret_in_repr(self):
        storage = from_env({"RYFT_ETL_STORAGE": "supabase", "RYFT_ETL_STORAGE_REGION": REGION,
                            "SUPABASE_PROJECT_REF": "abcdefghijklmnopqrst",
                            "RYFT_ETL_STORAGE_CREDENTIALS": json.dumps({"access_key_id": KEY_ID,
                                                                        "secret_access_key": SECRET})})
        self.assertIsInstance(storage, S3Storage)
        self.assertEqual((storage.endpoint, storage.bucket),
                         ("https://abcdefghijklmnopqrst.supabase.co/storage/v1/s3", BUCKET))
        self.assertNotIn(SECRET, repr(storage))

    def test_object_names_are_versioned_and_safe(self):
        self.assertEqual(object_names("off", "DE", REVISION, "c" * 64),
                         (f"off/de/{REVISION}/{'c' * 64}.parquet", f"off/de/{REVISION}/manifest.json"))
        for revision in ("../x", "A" * 40, "", "a/b"):
            with self.subTest(revision=revision), self.assertRaises(StorageError):
                object_names("off", "DE", revision, "c" * 64)
        with self.assertRaises(StorageError):
            object_names("off", "DE", REVISION, "not-a-digest")


class BackendCases:
    """The same cases against each backend; `storage()` and `stored()` come from the subclass."""

    def setUp(self):
        self.work = Path(self.enterContext(TemporaryDirectory()))
        self.out = self.work / "out"
        self.out.mkdir()

    def test_publish_then_fetch_returns_the_same_bytes_and_manifest(self):
        path = extract(self.work)
        manifest = manifest_for(path)
        published = publish(self.storage(), path, manifest)
        self.assertEqual(published["object"], f"off/de/{REVISION}/{manifest['sha256']}.parquet")
        local, fetched, digest = fetch(self.storage(), "off", "DE", REVISION, manifest["sha256"], self.out)
        self.assertEqual(local.read_bytes(), path.read_bytes())
        self.assertEqual(fetched, manifest)
        self.assertEqual(digest, published["manifest_sha256"])
        self.assertEqual(digest, hashlib.sha256(catalog_storage.manifest_bytes(manifest)).hexdigest())

    def test_columns_in_file_order_survive_the_sorted_manifest(self):
        """A real extract's columns are not alphabetical (code, countries_tags, categories_tags, ...), and the stored
        manifest sorts the schema's keys: the fetch must still accept it, and refuse columns the schema lacks."""
        path = extract(self.work)
        schema = {"code": "VARCHAR", "countries_tags": "VARCHAR[]", "categories_tags": "VARCHAR[]"}
        manifest = build_manifest(path, provider="off", market="DE", revision=REVISION, source="test",
                                  source_sha256=None, rows=3, schema=schema, tool_version="test")
        publish(self.storage(), path, manifest)
        _, fetched, _ = fetch(self.storage(), "off", "DE", REVISION, manifest["sha256"], self.out)
        self.assertEqual(fetched["columns"], ["code", "countries_tags", "categories_tags"])
        self.assertNotEqual(list(fetched["schema"]), fetched["columns"])  # what broke the strict comparison
        _, manifest_name = object_names("off", "DE", REVISION, manifest["sha256"])
        for columns in (["code", "countries_tags"], ["code", "code", "countries_tags", "categories_tags"]):
            with self.subTest(columns=columns):
                self.tamper(manifest_name, catalog_storage.manifest_bytes({**manifest, "columns": columns}))
                with self.assertRaisesRegex(IntegrityError, "size, rows or columns"):
                    fetch(self.storage(), "off", "DE", REVISION, manifest["sha256"], self.out)

    def test_a_tampered_object_is_refused_and_leaves_no_file(self):
        path = extract(self.work)
        manifest = manifest_for(path)
        publish(self.storage(), path, manifest)
        self.tamper(manifest["object"], b"PAR1 other bytes, same length!PAR1"[:manifest["bytes"]])
        with self.assertRaises(IntegrityError):
            fetch(self.storage(), "off", "DE", REVISION, manifest["sha256"], self.out)
        self.assertEqual(list(self.out.iterdir()), [])

    def test_a_manifest_of_another_extract_is_refused_before_the_data_is_read(self):
        path = extract(self.work)
        manifest = manifest_for(path)
        publish(self.storage(), path, manifest)
        _, manifest_name = object_names("off", "DE", REVISION, manifest["sha256"])
        for change in ({"revision": "b" * 40}, {"sha256": "d" * 64}, {"format": "other/1"}, {"bytes": 0}):
            with self.subTest(change=change):
                self.tamper(manifest_name, catalog_storage.manifest_bytes({**manifest, **change}))
                with self.assertRaises(IntegrityError):
                    fetch(self.storage(), "off", "DE", REVISION, manifest["sha256"], self.out)
                self.assertEqual(list(self.out.iterdir()), [])
        with self.assertRaises(StorageError):  # nothing under another digest
            fetch(self.storage(), "off", "DE", REVISION, "e" * 64, self.out)

    def test_objects_are_never_replaced(self):
        path = extract(self.work)
        manifest = manifest_for(path)
        publish(self.storage(), path, manifest)
        publish(self.storage(), path, manifest_for(path, created_at=datetime.now(timezone.utc) + timedelta(days=1)))
        with self.assertRaisesRegex(IntegrityError, "refusing to replace"):
            publish(self.storage(), path, {**manifest, "rows": 4})
        with self.assertRaisesRegex(IntegrityError, "changed after its manifest"):
            path.write_bytes(b"changed")
            publish(self.storage(), path, manifest)

    def test_prune_keeps_the_two_newest_revisions(self):
        start = datetime(2026, 10, 1, tzinfo=timezone.utc)
        revisions = [str(index) * 40 for index in range(1, 5)]
        for index, revision in enumerate(revisions):
            path = extract(self.work, f"PAR1 {revision} PAR1".encode(), name=f"{index}.parquet")
            publish(self.storage(), path, manifest_for(path, revision=revision,
                                                       created_at=start + timedelta(days=30 * index)))
        self.assertEqual(sorted(prune(self.storage(), "off", "DE")), revisions[:2])
        self.assertEqual(self.storage().list_prefixes("off/de/"), [f"off/de/{revision}/" for revision in revisions[2:]])
        self.assertEqual(prune(self.storage(), "off", "DE"), [])
        with self.assertRaises(StorageError):
            prune(self.storage(), "off", "DE", keep=0)

    def test_a_refused_publish_leaves_no_orphan_object(self):
        """CB3: the stored manifest is checked before the upload, so another extract of the same revision is refused
        with nothing of it uploaded."""
        path = extract(self.work)
        manifest = manifest_for(path)
        publish(self.storage(), path, manifest)
        other = extract(self.work, b"PAR1 another extract of the same revision PAR1", name="other.parquet")
        refused = manifest_for(other)
        self.assertNotEqual(refused["object"], manifest["object"])
        with self.assertRaisesRegex(IntegrityError, "refusing to replace"):
            publish(self.storage(), other, refused)
        self.assertFalse(self.storage().exists(refused["object"]))
        self.assertTrue(self.storage().exists(manifest["object"]))

    def test_a_stored_manifest_that_is_not_an_object_is_an_integrity_error(self):
        """SB5: a list, a string or no JSON at all under the manifest's name refuses the publish, uploading nothing."""
        path = extract(self.work)
        manifest = manifest_for(path)
        _, manifest_name = object_names("off", "DE", REVISION, manifest["sha256"])
        for body in (b"[1, 2]", b'"a string"', b"not json"):
            with self.subTest(body=body):
                self.storage().put_bytes(manifest_name, body)
                with self.assertRaises(IntegrityError):
                    publish(self.storage(), path, manifest)
                self.assertFalse(self.storage().exists(manifest["object"]))

    def test_prune_deletes_only_the_object_its_manifest_names_exactly(self):
        """SB4: an old manifest naming any other object, even one in its own folder, is left alone with it."""
        start = datetime(2026, 10, 1, tzinfo=timezone.utc)
        revisions = [str(index) * 40 for index in range(1, 4)]
        manifests = []
        for index, revision in enumerate(revisions):
            path = extract(self.work, f"PAR1 {revision} PAR1".encode(), name=f"{index}.parquet")
            manifests.append(manifest_for(path, revision=revision, created_at=start + timedelta(days=30 * index)))
            publish(self.storage(), path, manifests[-1])
        oldest = manifests[0]
        stray = f"off/de/{revisions[0]}/keep-me.parquet"
        self.storage().put_bytes(stray, b"not the extract")
        _, manifest_name = object_names("off", "DE", revisions[0], oldest["sha256"])
        for named in (stray, f"off/de/{revisions[1]}/{manifests[1]['sha256']}.parquet"):
            with self.subTest(named=named):
                self.storage().put_bytes(manifest_name, catalog_storage.manifest_bytes({**oldest, "object": named}))
                self.assertEqual(prune(self.storage(), "off", "DE"), [])
                for kept in (stray, oldest["object"], manifests[1]["object"], manifest_name):
                    self.assertTrue(self.storage().exists(kept), kept)


class LocalStorageTests(BackendCases, unittest.TestCase):
    def setUp(self):
        super().setUp()
        self.root = self.work / "bucket"

    def storage(self):
        return LocalStorage(self.root)

    def tamper(self, name, data):
        (self.root / name).write_bytes(data)

    def test_unsafe_names_are_refused(self):
        for name in ("../escape", "/abs", "a//b", ""):
            with self.subTest(name=name), self.assertRaises(StorageError):
                self.storage().put_bytes(name, b"x")


class SupabaseStorageTests(BackendCases, unittest.TestCase):
    def setUp(self):
        super().setUp()
        self.server = StubS3()
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)

    def storage(self, secret=SECRET):
        return from_env({"RYFT_ETL_STORAGE": "supabase", "RYFT_ETL_STORAGE_ENDPOINT": self.server.endpoint,
                         "RYFT_ETL_STORAGE_REGION": REGION,
                         "RYFT_ETL_STORAGE_CREDENTIALS": json.dumps({"access_key_id": KEY_ID,
                                                                     "secret_access_key": secret})})

    def tamper(self, name, data):
        self.server.objects[name] = data

    def test_a_wrong_secret_is_refused_by_the_server_and_never_printed(self):
        path = extract(self.work)
        with self.assertRaisesRegex(StorageError, "HTTP 403") as caught:
            publish(self.storage(secret="wrong-secret"), path, manifest_for(path))
        self.assertNotIn("wrong-secret", str(caught.exception))
        self.assertEqual(self.server.objects, {})

    def test_a_republish_uploads_nothing_and_the_manifest_comes_after_the_data(self):
        path = extract(self.work)
        manifest = manifest_for(path)
        publish(self.storage(), path, manifest)
        puts = [key for method, key in self.server.log if method == "PUT"]
        self.assertEqual(puts, [manifest["object"], f"off/de/{REVISION}/manifest.json"])
        self.server.log.clear()
        publish(self.storage(), path, manifest)
        self.assertNotIn("PUT", [method for method, _ in self.server.log])

    def test_a_bad_manifest_is_refused_without_reading_the_object(self):
        path = extract(self.work)
        manifest = manifest_for(path)
        publish(self.storage(), path, manifest)
        self.tamper(f"off/de/{REVISION}/manifest.json", catalog_storage.manifest_bytes({**manifest, "rows": -1}))
        self.server.log.clear()
        with self.assertRaises(IntegrityError):
            fetch(self.storage(), "off", "DE", REVISION, manifest["sha256"], self.out)
        self.assertNotIn(("GET", manifest["object"]), self.server.log)

    def test_a_redirect_is_refused_and_never_followed(self):
        """SB2: a 3xx is a StorageError; the signed request is never resent to the Location."""
        path = extract(self.work)
        manifest = manifest_for(path)
        publish(self.storage(), path, manifest)
        _, manifest_name = object_names("off", "DE", REVISION, manifest["sha256"])
        elsewhere = f"http://127.0.0.1:{self.server.server_address[1]}/storage/v1/s3/{BUCKET}/elsewhere"
        for status in (301, 302, 303, 307, 308, 300, 304):
            with self.subTest(status=status):
                self.server.redirect = (status, elsewhere)
                self.server.log.clear()
                with self.assertRaisesRegex(StorageError, f"HTTP {status}") as caught:
                    fetch(self.storage(), "off", "DE", REVISION, manifest["sha256"], self.out)
                self.assertNotIsInstance(caught.exception, IntegrityError)
                self.assertEqual(self.server.log, [("GET", manifest_name)])  # one request, nothing to "elsewhere"
                self.assertEqual(list(self.out.iterdir()), [])
        self.server.log.clear()
        with self.assertRaisesRegex(StorageError, "HTTP 302 \\(a redirect\\)"):
            self.server.redirect = (302, elsewhere)
            self.storage().exists(manifest["object"])
        self.assertEqual(self.server.log, [("HEAD", manifest["object"])])


if __name__ == "__main__":
    unittest.main()
