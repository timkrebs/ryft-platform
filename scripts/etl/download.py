"""Resolve official release artifacts and stage bounded USDA archives."""

from __future__ import annotations

import hashlib
import re
import shutil
import sys
import zipfile
from dataclasses import dataclass, replace
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import urljoin, urlparse
from uuid import uuid4

import httpx

FDC = "https://fdc.nal.usda.gov"
FDC_RELEASES = f"{FDC}/download-datasets/"
OFF_REPO = "https://huggingface.co/datasets/openfoodfacts/product-database"
OFF_METADATA = "https://huggingface.co/api/datasets/openfoodfacts/product-database"
CLIENT_HEADERS = {"User-Agent": "RYFT-Nutrition-ETL/1.0 (https://ryftlab.de)"}
# Sent with every USDA archive request: a cache between us and USDA must not answer with a stale ZIP (D313).
NO_CACHE_HEADERS = {"Cache-Control": "no-cache", "Pragma": "no-cache"}
USDA_ATTEMPTS = 3
ZIP_LIMIT = 64 * 1024**2
CSV_LIMIT = 192 * 1024**2
RELEASE_PATTERN = re.compile(
    r"/fdc-datasets/FoodData_Central_(foundation_food|sr_legacy_food)_csv_(\d{4}-\d{2}(?:-\d{2})?)\.zip$"
)
USDA_TABLES = {"food.csv", "food_nutrient.csv", "food_category.csv", "nutrient.csv", "food_portion.csv", "measure_unit.csv"}
REQUIRED_USDA_TABLES = {"food.csv", "food_nutrient.csv"}
SHA256_PATTERN = re.compile(r"[0-9a-f]{64}")
# USDA names the folder inside an archive after the kind and the release: FoodData_Central_foundation_food_csv_2025-12-18/.
RELEASE_FOLDER = re.compile(r"FoodData_Central_[a-z_]+_csv_(\d{4}-\d{2}(?:-\d{2})?)")


@dataclass(frozen=True)
class Release:
    location: str
    version: str


class MissingUSDATables(ValueError):
    """An official ZIP was downloaded but lacks tables required by the importer."""


class StaleUSDARelease(MissingUSDATables):
    """The archive's own release folder is older than the release requested (an older ZIP at a newer URL)."""

    def __init__(self, message: str, folder: str) -> None:
        super().__init__(message)
        self.folder = folder


class ReleaseLinks(HTMLParser):
    def __init__(self) -> None:
        super().__init__()
        self.releases: dict[str, dict[str, Release]] = {}

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        if tag != "a":
            return
        link = dict(attrs).get("href")
        if not link:
            return
        url = urljoin(FDC_RELEASES, link)
        parsed = urlparse(url)
        found = RELEASE_PATTERN.fullmatch(parsed.path)
        if parsed.scheme != "https" or parsed.netloc != urlparse(FDC).netloc or not found:
            return
        kind, day = found.groups()
        self.releases.setdefault(kind, {}).setdefault(day, Release(url, day))


def resolve_usda(client: httpx.Client) -> dict[str, list[Release]]:
    response = client.get(FDC_RELEASES)
    response.raise_for_status()
    page = ReleaseLinks()
    page.feed(response.text)
    return {
        kind: sorted(releases.values(), key=lambda release: release.version, reverse=True)
        for kind, releases in page.releases.items()
    }


OFF_REVISION = re.compile(r"[a-f0-9]{40}")


def pinned_off(revision: str) -> Release:
    """The OFF Parquet at one immutable Hugging Face revision (40 hex), without asking which is the latest."""
    if not OFF_REVISION.fullmatch(revision or ""):
        raise ValueError("an OFF revision is exactly 40 lowercase hex characters")
    return Release(f"{OFF_REPO}/resolve/{revision}/food.parquet", revision)


def resolve_off(client: httpx.Client, local: Path | None = None) -> Release:
    if local is not None:
        return Release(str(local.resolve()), f"local-{file_sha256(local)}")
    response = client.get(OFF_METADATA)
    response.raise_for_status()
    metadata = response.json()
    revision = metadata.get("sha") if isinstance(metadata, dict) else None
    if not isinstance(revision, str) or not re.fullmatch(r"[a-f0-9]{40}", revision):
        raise ValueError("OFF metadata did not identify an immutable dataset revision")
    return Release(f"{OFF_REPO}/resolve/{revision}/food.parquet", revision)


def off_parquet_sha256(client: httpx.Client, revision: str) -> str:
    """The SHA-256 Hugging Face records for food.parquet at one revision (the LFS object ID in the repository tree):
    the input digest of a release read from that revision. DuckDB reads the file in ranges, so these bytes are not
    hashed here; the revision is immutable and names them, and the storage extract (catalog_storage) is the path
    whose bytes are hashed before a run reads them."""
    if not OFF_REVISION.fullmatch(revision or ""):
        raise ValueError("an OFF revision is exactly 40 lowercase hex characters")
    response = client.get(f"{OFF_METADATA}/tree/{revision}")
    response.raise_for_status()
    entries = response.json()
    for entry in entries if isinstance(entries, list) else ():
        lfs = entry.get("lfs") if isinstance(entry, dict) and entry.get("path") == "food.parquet" else None
        oid = lfs.get("oid") if isinstance(lfs, dict) else None
        if isinstance(oid, str) and SHA256_PATTERN.fullmatch(oid):
            return oid
    raise ValueError(f"Hugging Face did not report the sha256 of food.parquet at revision {revision}")


def file_sha256(path: Path) -> str:
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def download_usda(client: httpx.Client, release: Release, directory: Path) -> Path:
    archive = directory / "release.zip"
    total = 0
    with client.stream("GET", release.location, headers=NO_CACHE_HEADERS) as response:
        response.raise_for_status()
        if int(response.headers.get("Content-Length", 0)) > ZIP_LIMIT:
            raise ValueError("USDA archive exceeds its download limit")
        with archive.open("wb") as dest:
            for data in response.iter_bytes(chunk_size=256 * 1024):
                total += len(data)
                if total > ZIP_LIMIT:
                    raise ValueError("USDA archive exceeds its download limit")
                dest.write(data)
    return archive


def stage_usda(client: httpx.Client, releases: list[Release], directory: Path, kind: str = "usda",
               pin: str | None = None) -> tuple[Path, dict[str, Path], Release, str]:
    """Stage the newest release, retrying stale content, and never fall back to an older release (D313).

    USDA can replace the bytes at an existing release URL while caches still serve its old ZIP. Every attempt asks for
    a fresh URL (a new query parameter) with no-cache headers. After USDA_ATTEMPTS attempts that still lack the tables,
    or still carry an older release folder, the kind fails: importing an older release under the newest one's name
    would hide the problem. A ZIP without such a folder is no evidence either way; the digest pin (check_digest, run
    on the downloaded bytes before anything is extracted, and final) is what binds a write to the archive its dry run
    checked. Returns the archive, its tables, the release and the archive's sha256 (hashed once, here).
    """
    latest = releases[0]
    for attempt in range(1, USDA_ATTEMPTS + 1):
        fresh = httpx.URL(latest.location).copy_merge_params({"ryft_retry": uuid4().hex})
        archive = download_usda(client, replace(latest, location=str(fresh)), directory)
        digest = file_sha256(archive)
        check_digest(kind, digest, pin)  # fail before the archive is opened
        try:
            files = extract_usda(archive, directory, release=latest.version)
        except MissingUSDATables as error:
            if attempt == USDA_ATTEMPTS:
                problem = (f"stale (folder names {error.folder})" if isinstance(error, StaleUSDARelease)
                           else f"{error}; still incomplete")
                raise MissingUSDATables(
                    f"USDA release {latest.version}: {problem} after {attempt} attempts, "
                    "not falling back to an older release") from error
            print(f"USDA release {latest.version}: {error}; attempt {attempt} of {USDA_ATTEMPTS}, retrying with a fresh URL",
                  file=sys.stderr, flush=True)
        else:
            return archive, files, latest, digest
    raise AssertionError("USDA attempts exhausted")


def check_digest(kind: str, actual: str, expected: str | None) -> None:
    """A write binds to the archive its dry run checked. A mismatch is final: no retry, no fallback."""
    if expected is not None and actual != expected:
        raise ValueError(f"{kind}: the staged archive has sha256 {actual}, the pinned digest is {expected}; "
                         "rerun the dry run and pass the sha256 it prints")


def check_release_folder(names: list[str], release: str) -> None:
    """Stale content: a folder of the archive is dated strictly before the release being staged.

    A date that is a prefix of the other (an SR Legacy URL says `2018-04`, its folder may say `2018-04-02`) is the
    same release, and a later folder is a re-publication: neither is stale.
    """
    for name in names:
        for folder in Path(name).parent.parts:
            found = RELEASE_FOLDER.fullmatch(folder)
            if not found:
                continue
            date = found.group(1)
            if date < release and not (date.startswith(release) or release.startswith(date)):
                raise StaleUSDARelease(f"the archive holds release {date} ({folder}), older than {release}", date)


def extract_usda(archive: Path, directory: Path, release: str | None = None) -> dict[str, Path]:
    """Extract selected CSVs to fixed destinations, validating sizes and normalizing text.

    With `release`, the folder the required tables sit in must not be older than it (check_release_folder).
    """
    with zipfile.ZipFile(archive) as source:
        members: dict[str, zipfile.ZipInfo] = {}
        for member in source.infolist():
            name = Path(member.filename).name
            if name not in USDA_TABLES or member.is_dir():
                continue
            if name in members:
                raise ValueError(f"duplicate USDA archive member: {name}")
            members[name] = member
        missing = REQUIRED_USDA_TABLES - members.keys()
        if missing:
            raise MissingUSDATables(f"missing USDA CSV tables: {', '.join(sorted(missing))}")
        if release is not None:
            check_release_folder([members[name].filename for name in sorted(REQUIRED_USDA_TABLES)], release)
        if sum(m.file_size for m in members.values()) > CSV_LIMIT:
            raise ValueError("USDA CSV tables exceed the extraction limit")
        output = {}
        for name, member in members.items():
            dest = directory / name
            with source.open(member) as compressed, dest.open("wb") as staged:
                shutil.copyfileobj(compressed, staged, length=256 * 1024)
            if not is_utf8(dest):
                transcode_legacy_csv(dest)
            output[name] = dest
        return output


def is_utf8(path: Path) -> bool:
    try:
        with path.open(encoding="utf-8-sig") as text:
            while text.read(256 * 1024):
                pass
    except UnicodeDecodeError:
        return False
    return True


def transcode_legacy_csv(path: Path) -> None:
    output = path.with_suffix(".utf8")
    with path.open(encoding="latin-1", newline="") as src, output.open("w", encoding="utf-8", newline="") as dst:
        while chunk := src.read(256 * 1024):
            dst.write(chunk)
        if dst.tell() > CSV_LIMIT:
            raise ValueError("normalized legacy CSV exceeds the size limit")
    output.replace(path)
