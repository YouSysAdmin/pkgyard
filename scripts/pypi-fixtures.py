#!/usr/bin/env python3
# Builds the Python distributions the pypi tests and e2e-pypi use, a wheel and an sdist of hello-pkgyard 1.0.0 that
# needs six, written byte for byte the same every run (a fixed time, sorted entries), so the digests the tests name
# hold. Usage: python3 -I scripts/pypi-fixtures.py [out dir]
import base64
import gzip
import hashlib
import io
import os
import sys
import tarfile
import zipfile

out = sys.argv[1] if len(sys.argv) > 1 else "internal/domain/pypi/testdata"
os.makedirs(out, exist_ok=True)

name, dist, version = "hello-pkgyard", "hello_pkgyard", "1.0.0"
stamp = (2026, 1, 1, 0, 0, 0)
metadata = f"""Metadata-Version: 2.1
Name: {name}
Version: {version}
Summary: A package for the pkgyard tests.
Requires-Python: >=3.8
Requires-Dist: six

hello-pkgyard says hello.
"""
module = 'def hi():\n    return "hello from a private wheel"\n'

# The wheel: the module, then dist-info with RECORD last, listing every other file's digest.
info = f"{dist}-{version}.dist-info"
files = {
    f"{dist}/__init__.py": module,
    f"{info}/METADATA": metadata,
    f"{info}/WHEEL": "Wheel-Version: 1.0\nGenerator: pkgyard-fixtures\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
    f"{info}/top_level.txt": f"{dist}\n",
}
record = ""
for path, body in files.items():
    raw = body.encode()
    digest = base64.urlsafe_b64encode(hashlib.sha256(raw).digest()).rstrip(b"=").decode()
    record += f"{path},sha256={digest},{len(raw)}\n"
files[f"{info}/RECORD"] = record + f"{info}/RECORD,,\n"

with zipfile.ZipFile(os.path.join(out, f"{dist}-{version}-py3-none-any.whl"), "w", zipfile.ZIP_DEFLATED) as z:
    for path, body in files.items():
        entry = zipfile.ZipInfo(path, stamp)
        entry.external_attr = 0o644 << 16
        entry.compress_type = zipfile.ZIP_DEFLATED
        z.writestr(entry, body)

# The sdist: PKG-INFO and what setuptools builds it from.
top = f"{dist}-{version}"
sources = {
    f"{top}/PKG-INFO": metadata,
    f"{top}/pyproject.toml": f"""[build-system]
requires = ["setuptools>=61"]
build-backend = "setuptools.build_meta"

[project]
name = "{name}"
version = "{version}"
requires-python = ">=3.8"
dependencies = ["six"]
""",
    f"{top}/{dist}/__init__.py": module,
}
buf = io.BytesIO()
with tarfile.open(fileobj=buf, mode="w", format=tarfile.PAX_FORMAT) as t:
    for path, body in sorted(sources.items()):
        raw = body.encode()
        entry = tarfile.TarInfo(path)
        entry.size, entry.mtime, entry.mode = len(raw), 1767225600, 0o644
        t.addfile(entry, io.BytesIO(raw))
with open(os.path.join(out, f"{top}.tar.gz"), "wb") as f:
    f.write(gzip.compress(buf.getvalue(), mtime=0))
