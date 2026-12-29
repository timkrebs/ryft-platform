"""Versioned catalog extracts in a private bucket (D474). Standard library only. Off by default.

A complete OFF market dry run can publish the rows it read (the projected columns of the market's rows, as Parquet)
with a manifest; a later dry run and the write read that object instead of scanning the whole upstream file, and both
read the same bytes: the object is named by its SHA-256, and `fetch` checks the manifest and then the SHA-256 and size
of the downloaded copy before the run reads a row.

    <provider>/<market>/<revision>/<sha256>.parquet
    <provider>/<market>/<revision>/manifest.json   (sha256, bytes, rows, columns and types, source, created_at, tool)

The manifest is written after the data, so a manifest names only an object that is complete, and an existing
manifest is checked before any upload, so a refused publish leaves no object behind. Objects are never overwritten.
`prune` keeps the newest KEEP_REVISIONS manifests per (provider, market) and deletes the older ones.

Backends (RYFT_ETL_STORAGE): `off` (default: no storage, the run reads upstream), `local` (a directory: tests and
local runs) and `supabase` (Supabase Storage through its S3-compatible endpoint, signed with SigV4). The Supabase
credential is an S3 access key pair. Its real scope: it reaches no database and no Auth, but within Storage it is
project-wide, every bucket of the project, read and write, and it bypasses Storage's row-level security. That is
why nothing personal may be kept in Supabase Storage on this project (D474), and why the key is rotated like a
service credential (OPERATIONS.md). The project's service key is never used. The key pair arrives as JSON in
RYFT_ETL_STORAGE_CREDENTIALS, from Secret Manager in the Cloud Run job. Nothing personal goes in: catalog rows only.
Redirects are refused, never followed: a signed request is sent to the endpoint and nowhere else.
"""

from __future__ import annotations

import hashlib
import hmac
import json
import os
import re
import shutil
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ElementTree
from datetime import datetime, timezone
from pathlib import Path

FORMAT = "ryft-catalog-extract/1"
KEEP_REVISIONS = 2
DEFAULT_BUCKET = "catalog-extracts"
MAX_OBJECT_BYTES = 2 * 1024**3
MAX_MANIFEST_BYTES = 1024**2
CHUNK = 1024**2
SEGMENT = re.compile(r"[a-z0-9][a-z0-9-]{0,99}")
SHA256 = re.compile(r"[0-9a-f]{64}")
BUCKET = re.compile(r"[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]")
REGION = re.compile(r"[a-z]{2}-[a-z]+-[0-9]")
PROJECT_REF = re.compile(r"[a-z0-9]{20}")
EMPTY_SHA256 = hashlib.sha256(b"").hexdigest()
MANIFEST_KEYS = {"format", "provider", "market", "revision", "source", "source_sha256", "object", "sha256", "bytes",
                 "rows", "columns", "schema", "created_at", "tool_version"}


class StorageError(ValueError):
    """A storage call failed or was refused. Messages name the object, never a credential."""


class IntegrityError(StorageError):
    """A manifest or an object is not what its name and manifest promise."""


def prefix(provider: str, market: str, revision: str | None = None) -> str:
    parts = [provider, market.lower()] + ([revision] if revision is not None else [])
    for part in parts:
        if not SEGMENT.fullmatch(part):
            raise StorageError(f"unsafe object name segment {part!r}")
    return "/".join(parts) + "/"


def object_names(provider: str, market: str, revision: str, sha256: str) -> tuple[str, str]:
    """The data object and the manifest of one extract."""
    if not SHA256.fullmatch(sha256):
        raise StorageError("an extract is named by 64 lowercase hex characters")
    base = prefix(provider, market, revision)
    return f"{base}{sha256}.parquet", f"{base}manifest.json"


def file_digest(path: Path) -> tuple[str, int]:
    with path.open("rb") as stream:
        digest = hashlib.file_digest(stream, "sha256").hexdigest()
    return digest, path.stat().st_size


def manifest_bytes(manifest: dict) -> bytes:
    return json.dumps(manifest, sort_keys=True, separators=(",", ":")).encode()


def manifest_sha256(manifest: dict) -> str:
    return hashlib.sha256(manifest_bytes(manifest)).hexdigest()


def build_manifest(path: Path, *, provider: str, market: str, revision: str, source: str, source_sha256: str | None,
                   rows: int, schema: dict[str, str], tool_version: str, created_at: datetime | None = None) -> dict:
    sha, size = file_digest(path)
    data, _ = object_names(provider, market, revision, sha)
    return {"format": FORMAT, "provider": provider, "market": market, "revision": revision, "source": source,
            "source_sha256": source_sha256, "object": data, "sha256": sha, "bytes": size, "rows": rows,
            "columns": list(schema), "schema": dict(schema), "tool_version": tool_version,
            "created_at": (created_at or datetime.now(timezone.utc)).isoformat(timespec="seconds")}


def check_manifest(manifest: object, provider: str, market: str, revision: str, sha256: str) -> dict:
    """The manifest of exactly this extract, well formed, or IntegrityError. Checked before the data is fetched."""
    if not isinstance(manifest, dict) or set(manifest) != MANIFEST_KEYS or manifest.get("format") != FORMAT:
        raise IntegrityError("the manifest is not a catalog extract manifest of this format")
    data, _ = object_names(provider, market, revision, sha256)
    expected = {"provider": provider, "market": market, "revision": revision, "sha256": sha256, "object": data}
    wrong = sorted(key for key, value in expected.items() if manifest[key] != value)
    if wrong:
        raise IntegrityError(f"the manifest does not describe this extract ({', '.join(wrong)} differ)")
    size, rows, columns, schema = manifest["bytes"], manifest["rows"], manifest["columns"], manifest["schema"]
    # `columns` keeps the file's order; `schema` is a mapping, stored with sorted keys (manifest_bytes), so a fetched
    # manifest lists them alphabetically: the two name the same columns, each once, in any order.
    if not (isinstance(size, int) and 0 < size <= MAX_OBJECT_BYTES and isinstance(rows, int) and rows >= 0
            and isinstance(columns, list) and columns and all(isinstance(name, str) for name in columns)
            and isinstance(schema, dict) and len(set(columns)) == len(columns) and set(columns) == set(schema)):
        raise IntegrityError("the manifest's size, rows or columns are not valid")
    return manifest


class LocalStorage:
    """A directory as the bucket: for tests and local runs."""

    def __init__(self, root: Path) -> None:
        self.root = Path(root)

    def __repr__(self) -> str:
        return f"LocalStorage({str(self.root)!r})"

    def _path(self, name: str) -> Path:
        parts = name.split("/")
        if not name or name.startswith("/") or any(part in ("", ".", "..") for part in parts):
            raise StorageError(f"unsafe object name {name!r}")
        return self.root.joinpath(*parts)

    def exists(self, name: str) -> bool:
        return self._path(name).is_file()

    def put_file(self, name: str, path: Path, sha256: str) -> None:
        target = self._path(name)
        target.parent.mkdir(parents=True, exist_ok=True)
        partial = target.with_name(target.name + ".partial")
        shutil.copyfile(path, partial)
        if file_digest(partial)[0] != sha256:
            partial.unlink()
            raise IntegrityError(f"{name}: the copy does not match its sha256")
        partial.replace(target)

    def put_bytes(self, name: str, data: bytes) -> None:
        target = self._path(name)
        target.parent.mkdir(parents=True, exist_ok=True)
        partial = target.with_name(target.name + ".partial")
        partial.write_bytes(data)
        partial.replace(target)

    def get_file(self, name: str, destination: Path, limit: int = MAX_OBJECT_BYTES) -> None:
        source = self._path(name)
        if not source.is_file():
            raise StorageError(f"{name}: not found")
        if source.stat().st_size > limit:
            raise IntegrityError(f"{name}: larger than {limit} bytes")
        shutil.copyfile(source, destination)

    def get_bytes(self, name: str, limit: int = MAX_MANIFEST_BYTES) -> bytes:
        source = self._path(name)
        if not source.is_file():
            raise StorageError(f"{name}: not found")
        if source.stat().st_size > limit:
            raise IntegrityError(f"{name}: larger than {limit} bytes")
        return source.read_bytes()

    def list_prefixes(self, under: str) -> list[str]:
        directory = self._path(under.rstrip("/"))
        if not directory.is_dir():
            return []
        return sorted(f"{under}{child.name}/" for child in directory.iterdir() if child.is_dir())

    def delete(self, name: str) -> None:
        """Delete one object, and the folders it leaves empty (a bucket has no empty folders either)."""
        target = self._path(name)
        target.unlink(missing_ok=True)
        folder = target.parent
        while folder != self.root and folder.is_dir() and not any(folder.iterdir()):
            folder.rmdir()
            folder = folder.parent


def _quote(value: str, safe: str = "-_.~") -> str:
    return urllib.parse.quote(value, safe=safe)


def signed_headers(method: str, url: str, headers: dict[str, str], payload_sha256: str, *, region: str,
                   access_key_id: str, secret_access_key: str, now: datetime) -> dict[str, str]:
    """AWS Signature Version 4 for S3 (path as sent, query sorted, every given header signed), the scheme Supabase
    Storage's S3 endpoint verifies. Returns the headers to send, `authorization` among them."""
    parts = urllib.parse.urlsplit(url)
    stamp = now.astimezone(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    day = stamp[:8]
    signed = {key.lower(): " ".join(str(value).split()) for key, value in headers.items()}
    signed.update({"host": parts.netloc, "x-amz-date": stamp, "x-amz-content-sha256": payload_sha256})
    names = sorted(signed)
    query = sorted(urllib.parse.parse_qsl(parts.query, keep_blank_values=True))
    canonical = "\n".join((
        method, parts.path or "/", "&".join(f"{_quote(key)}={_quote(value)}" for key, value in query),
        "".join(f"{name}:{signed[name]}\n" for name in names), ";".join(names), payload_sha256))
    scope = f"{day}/{region}/s3/aws4_request"
    to_sign = "\n".join(("AWS4-HMAC-SHA256", stamp, scope, hashlib.sha256(canonical.encode()).hexdigest()))
    key = ("AWS4" + secret_access_key).encode()
    for part in (day, region, "s3", "aws4_request"):
        key = hmac.new(key, part.encode(), hashlib.sha256).digest()
    signature = hmac.new(key, to_sign.encode(), hashlib.sha256).hexdigest()
    signed["authorization"] = (f"AWS4-HMAC-SHA256 Credential={access_key_id}/{scope}, "
                               f"SignedHeaders={';'.join(names)}, Signature={signature}")
    return signed


class RefuseRedirects(urllib.request.HTTPRedirectHandler):
    """Every redirect the default handler would follow (301, 302, 303, 307, 308) is a StorageError: following one
    would resend a signed request, its authorization header included, to a place the endpoint did not name (an
    http URL, another host). The other 3xx reach _send as HTTPError and are refused there."""

    def refuse(self, request, response, code, message, headers):
        response.close()
        raise StorageError(f"storage {request.get_method()} {urllib.parse.urlsplit(request.full_url).path} answered "
                           f"HTTP {code} (a redirect); refusing to follow it")

    http_error_301 = http_error_302 = http_error_303 = http_error_307 = http_error_308 = refuse


class S3Storage:
    """Supabase Storage (a private bucket) over its S3-compatible endpoint, path style:
    <endpoint>/<bucket>/<object>. urllib only; no proxy from the environment; no redirect followed; every request
    signed."""

    def __init__(self, endpoint: str, region: str, bucket: str, access_key_id: str, secret_access_key: str, *,
                 timeout: float = 120) -> None:
        self.endpoint = endpoint.rstrip("/")
        self.region = region
        self.bucket = bucket
        self._access_key_id = access_key_id
        self._secret = secret_access_key
        self.timeout = timeout
        self._opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), RefuseRedirects())

    def __repr__(self) -> str:
        return f"S3Storage({self.endpoint!r}, bucket={self.bucket!r})"

    def _url(self, name: str = "", query: dict[str, str] | None = None) -> str:
        path = _quote(self.bucket) + ("/" + "/".join(_quote(segment) for segment in name.split("/")) if name else "")
        url = f"{self.endpoint}/{path}"
        if query:
            url += "?" + "&".join(f"{_quote(key)}={_quote(value)}" for key, value in sorted(query.items()))
        return url

    def _send(self, method: str, url: str, *, body=None, size: int = 0, payload_sha256: str = EMPTY_SHA256,
              content_type: str | None = None, ok: tuple[int, ...] = (200,)):
        headers = {"content-type": content_type} if content_type else {}
        headers = signed_headers(method, url, headers, payload_sha256, region=self.region,
                                 access_key_id=self._access_key_id, secret_access_key=self._secret,
                                 now=datetime.now(timezone.utc))
        if body is not None:
            headers["content-length"] = str(size)
        request = urllib.request.Request(url, data=body, method=method, headers=headers)
        target = urllib.parse.urlsplit(url).path
        try:
            response = self._opener.open(request, timeout=self.timeout)
        except urllib.error.HTTPError as error:
            status = error.code
            error.close()
            if status in ok:
                return None
            raise StorageError(f"storage {method} {target} returned HTTP {status}") from None
        except (urllib.error.URLError, TimeoutError, OSError) as error:
            raise StorageError(f"storage {method} {target} failed ({type(error).__name__})") from None
        if response.status not in ok:
            response.close()
            raise StorageError(f"storage {method} {target} returned HTTP {response.status}")
        return response

    def exists(self, name: str) -> bool:
        response = self._send("HEAD", self._url(name), ok=(200, 404))
        if response is None:
            return False
        response.close()
        return True

    def put_file(self, name: str, path: Path, sha256: str) -> None:
        size = path.stat().st_size
        with path.open("rb") as stream:
            # The payload hash is signed, so a server that verifies x-amz-content-sha256 refuses a body whose sha256
            # differs. Whether Supabase Storage checks it is not verified here; the guarantee is fetch(), which checks
            # the downloaded bytes against the name and the manifest before a run reads them.
            self._send("PUT", self._url(name), body=stream, size=size, payload_sha256=sha256,
                       content_type="application/octet-stream").close()

    def put_bytes(self, name: str, data: bytes) -> None:
        self._send("PUT", self._url(name), body=data, size=len(data), payload_sha256=hashlib.sha256(data).hexdigest(),
                   content_type="application/json").close()

    def _read(self, response, write, limit: int, name: str) -> None:
        total = 0
        with response:
            while chunk := response.read(CHUNK):
                total += len(chunk)
                if total > limit:
                    raise IntegrityError(f"{name}: larger than {limit} bytes")
                write(chunk)

    def get_file(self, name: str, destination: Path, limit: int = MAX_OBJECT_BYTES) -> None:
        response = self._send("GET", self._url(name))
        with destination.open("wb") as output:
            self._read(response, output.write, limit, name)

    def get_bytes(self, name: str, limit: int = MAX_MANIFEST_BYTES) -> bytes:
        chunks: list[bytes] = []
        self._read(self._send("GET", self._url(name)), chunks.append, limit, name)
        return b"".join(chunks)

    def list_prefixes(self, under: str) -> list[str]:
        found: list[str] = []
        token = None
        while True:
            query = {"list-type": "2", "prefix": under, "delimiter": "/"}
            if token:
                query["continuation-token"] = token
            body = self.get_list(self._url(query=query))
            root = ElementTree.fromstring(body)
            for element in root.iter():
                if element.tag.endswith("CommonPrefixes"):
                    for child in element:
                        if child.tag.endswith("Prefix") and child.text:
                            found.append(child.text)
            truncated = next((e.text for e in root.iter() if e.tag.endswith("IsTruncated")), "false")
            token = next((e.text for e in root.iter() if e.tag.endswith("NextContinuationToken")), None)
            if truncated != "true" or not token:
                return sorted(found)

    def get_list(self, url: str) -> bytes:
        chunks: list[bytes] = []
        self._read(self._send("GET", url), chunks.append, MAX_MANIFEST_BYTES, "list")
        return b"".join(chunks)

    def delete(self, name: str) -> None:
        response = self._send("DELETE", self._url(name), ok=(200, 204, 404))
        if response is not None:
            response.close()


def from_env(env: dict[str, str] | None = None):
    """The configured storage, or None when it is off (the default). A half configuration is refused."""
    env = os.environ if env is None else env
    mode = env.get("RYFT_ETL_STORAGE", "off").strip().lower()
    if mode in ("", "off"):
        return None
    if mode == "local":
        root = env.get("RYFT_ETL_STORAGE_DIR", "")
        if not root:
            raise StorageError("RYFT_ETL_STORAGE=local needs RYFT_ETL_STORAGE_DIR")
        return LocalStorage(Path(root))
    if mode != "supabase":
        raise StorageError("RYFT_ETL_STORAGE is off, local or supabase")
    endpoint = env.get("RYFT_ETL_STORAGE_ENDPOINT", "")
    if not endpoint:
        ref = env.get("SUPABASE_PROJECT_REF", "")
        if not PROJECT_REF.fullmatch(ref):
            raise StorageError("set RYFT_ETL_STORAGE_ENDPOINT or the image's SUPABASE_PROJECT_REF")
        endpoint = f"https://{ref}.supabase.co/storage/v1/s3"
    parts = urllib.parse.urlsplit(endpoint)
    loopback = parts.scheme == "http" and parts.hostname in ("127.0.0.1", "localhost")
    if not (parts.scheme == "https" or loopback) or parts.query or parts.fragment or "@" in parts.netloc:
        raise StorageError("the storage endpoint must be https (http only on the loopback, for tests)")
    region = env.get("RYFT_ETL_STORAGE_REGION", "")
    bucket = env.get("RYFT_ETL_STORAGE_BUCKET", DEFAULT_BUCKET)
    if not REGION.fullmatch(region) or not BUCKET.fullmatch(bucket):
        raise StorageError("RYFT_ETL_STORAGE_REGION (the project's region) and RYFT_ETL_STORAGE_BUCKET must be set")
    try:
        credentials = json.loads(env.get("RYFT_ETL_STORAGE_CREDENTIALS", ""))
        key_id, secret = credentials["access_key_id"], credentials["secret_access_key"]
    except (ValueError, TypeError, KeyError):
        raise StorageError("RYFT_ETL_STORAGE_CREDENTIALS must be JSON with access_key_id and "
                           "secret_access_key") from None
    if not (isinstance(key_id, str) and key_id and isinstance(secret, str) and secret):
        raise StorageError("RYFT_ETL_STORAGE_CREDENTIALS must be JSON with access_key_id and secret_access_key")
    return S3Storage(endpoint, region, bucket, key_id, secret)


def _present_manifest(storage, name: str) -> dict | None:
    """The manifest already stored under `name`, or None. Unreadable or not an object: IntegrityError."""
    if not storage.exists(name):
        return None
    try:
        present = json.loads(storage.get_bytes(name))
    except ValueError:
        raise IntegrityError(f"{name}: not JSON") from None
    if not isinstance(present, dict):
        raise IntegrityError(f"{name}: not a manifest object")
    return present


def publish(storage, path: Path, manifest: dict) -> dict:
    """Upload an extract, then its manifest. A manifest already there (one per revision) is checked FIRST: it must
    be identical but for created_at, else the publish is refused before any byte is uploaded, so a refusal leaves no
    orphan object. An extract already there (same name = same sha256) is not uploaded again. Objects are never
    replaced."""
    data, manifest_name = object_names(manifest["provider"], manifest["market"], manifest["revision"],
                                       manifest["sha256"])
    if file_digest(path) != (manifest["sha256"], manifest["bytes"]):
        raise IntegrityError("the extract changed after its manifest was built")
    present = _present_manifest(storage, manifest_name)
    if present is not None and ({k: v for k, v in present.items() if k != "created_at"}
                                != {k: v for k, v in manifest.items() if k != "created_at"}):
        raise IntegrityError(f"{manifest_name} exists with other content; refusing to replace it")
    if not storage.exists(data):
        storage.put_file(data, path, manifest["sha256"])
    if present is None:
        body = manifest_bytes(manifest)
        storage.put_bytes(manifest_name, body)
    else:
        body = manifest_bytes(present)
    return {"object": data, "manifest": manifest_name, "manifest_sha256": hashlib.sha256(body).hexdigest()}


def fetch(storage, provider: str, market: str, revision: str, sha256: str, directory: Path) -> tuple[Path, dict, str]:
    """Download one extract into `directory` and prove it: the manifest first (exactly this extract), then the
    object's sha256 and size against the name and the manifest. Returns the local copy (the bytes a run reads), the
    manifest and the manifest's sha256. Anything else raises IntegrityError and leaves no file behind."""
    data, manifest_name = object_names(provider, market, revision, sha256)
    raw = storage.get_bytes(manifest_name)
    try:
        manifest = json.loads(raw)
    except ValueError:
        raise IntegrityError(f"{manifest_name}: not JSON") from None
    check_manifest(manifest, provider, market, revision, sha256)
    local = Path(directory) / f"{sha256}.parquet"
    try:
        storage.get_file(data, local, limit=manifest["bytes"])
        if file_digest(local) != (sha256, manifest["bytes"]):
            raise IntegrityError(f"{data}: the downloaded bytes do not match its sha256 and size")
    except BaseException:
        local.unlink(missing_ok=True)
        raise
    return local, manifest, hashlib.sha256(raw).hexdigest()


def prune(storage, provider: str, market: str, keep: int = KEEP_REVISIONS) -> list[str]:
    """Delete every extract of (provider, market) but the `keep` newest by manifest created_at. A revision folder
    without a readable manifest (an upload that never finished) is left alone, and so is one whose manifest names
    any object but exactly <provider>/<market>/<revision>/<its sha256>.parquet (never ours to delete). Returns the
    revisions deleted."""
    if keep < 1:
        raise StorageError("prune keeps at least one extract")
    base = prefix(provider, market)
    dated = []
    for folder in storage.list_prefixes(base):
        revision = folder[len(base):].strip("/")
        try:
            manifest = json.loads(storage.get_bytes(f"{folder}manifest.json"))
            data, manifest_name = object_names(provider, market, revision, str(manifest["sha256"]))
            if manifest["object"] != data or manifest_name != f"{folder}manifest.json":
                continue  # a manifest naming an object elsewhere is not ours to delete
            dated.append((str(manifest["created_at"]), revision, data, manifest_name))
        except (StorageError, ValueError, KeyError, TypeError):
            continue
    dated.sort(reverse=True)
    deleted = []
    for _, revision, data, manifest_name in dated[keep:]:
        storage.delete(data)  # the data first: a manifest never names a deleted object for long
        storage.delete(manifest_name)
        deleted.append(revision)
    return deleted
