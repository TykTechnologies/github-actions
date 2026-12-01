#!/usr/bin/env python3
"""Unpack a .deb or .rpm package so gitleaks can scan the files in it.

gitleaks does not open ar (.deb) or rpm archives, so a secret installed by a
package would otherwise go unseen by the build folder scan. Writes under DEST:

  data/        the files the package installs
  control/     the .deb maintainer scripts and metadata
  rpm-header   the raw .rpm header, which holds its scriptlets as plain text

Only regular files are written. Links, devices, absolute names and names with
a ".." component are skipped, so nothing in the package can write outside
DEST. Needs only the standard library, plus the zstd command for
zstd-compressed contents on Python older than 3.14.

Usage: extract-packages.py <package> <dest>
Prints the number of files written. Exits 3 if the package cannot be read.
"""
import bz2
import gzip
import io
import lzma
import os
import shutil
import struct
import subprocess
import sys
import tarfile
import threading
import zlib

CHUNK = 1 << 20


class Malformed(Exception):
    pass


class Bounded(io.RawIOBase):
    """Reads at most `size` bytes from `f`."""

    def __init__(self, f, size):
        self.f, self.left = f, size

    def readable(self):
        return True

    def readinto(self, b):
        n = min(len(b), self.left)
        if n == 0:
            return 0
        data = self.f.read(n)
        b[: len(data)] = data
        self.left -= len(data)
        return len(data)


def read_exact(f, n):
    data = f.read(n)
    if len(data) != n:
        raise Malformed("unexpected end of package")
    return data


class ZstdProcess:
    """Decompresses with the zstd command, fed from a thread."""

    def __init__(self, src):
        try:
            self.proc = subprocess.Popen(["zstd", "-dcq"], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        except OSError:
            raise Malformed("zstd-compressed contents need the zstd command")
        self.feeder = threading.Thread(target=self.feed, args=(src,), daemon=True)
        self.feeder.start()

    def feed(self, src):
        try:
            while True:
                chunk = src.read(CHUNK)
                if not chunk:
                    break
                self.proc.stdin.write(chunk)
        except (BrokenPipeError, ValueError):
            pass
        finally:
            try:
                self.proc.stdin.close()
            except BrokenPipeError:
                pass

    def read(self, n=-1):
        return self.proc.stdout.read(n)

    def finish(self):
        # zstd ends its output early on corrupt input, which would read as a
        # short but complete stream: only its exit status tells them apart.
        self.feeder.join()
        if self.proc.wait() != 0:
            raise Malformed("zstd could not decompress the package contents")


class Stream:
    """A decompressed stream that is read to the end and checked when done.

    Reading to the end makes gzip, xz and bzip2 verify their checksums, and
    the last bytes show whether a tar archive has its end-of-archive marker:
    tarfile takes a cut-off archive for a complete one.
    """

    def __init__(self, src):
        src = io.BufferedReader(src, CHUNK) if not hasattr(src, "peek") else src
        head = src.peek(6)[:6]
        self.process = None
        if head.startswith(b"\x1f\x8b"):
            self.f = gzip.GzipFile(fileobj=src)
        elif head.startswith(b"\xfd7zXZ\x00") or head.startswith(b"\x5d\x00\x00"):
            self.f = lzma.LZMAFile(src)
        elif head.startswith(b"BZh"):
            self.f = bz2.BZ2File(src)
        elif head.startswith(b"\x28\xb5\x2f\xfd"):
            try:
                from compression import zstd  # Python 3.14+
                self.f = zstd.ZstdFile(src)
            except ImportError:
                self.f = self.process = ZstdProcess(src)
        else:
            self.f = src
        self.tail = b""

    def read(self, n=-1):
        data = self.f.read(n)
        self.tail = (self.tail + data)[-1024:]
        return data

    def finish(self):
        while self.read(CHUNK):
            pass
        if self.process:
            self.process.finish()


def safe_target(dest, name):
    parts = [p for p in name.split("/") if p not in ("", ".")]
    if not parts or ".." in parts:
        return None
    target = os.path.realpath(os.path.join(dest, *parts))
    if not target.startswith(dest + os.sep):
        return None
    return target


def write_file(dest, name, src, size):
    target = safe_target(dest, name)
    if target is None:
        return 0
    os.makedirs(os.path.dirname(target), exist_ok=True)
    with open(target, "wb") as out:
        left = size
        while left:
            chunk = src.read(min(CHUNK, left))
            if not chunk:
                raise Malformed("unexpected end of package")
            out.write(chunk)
            left -= len(chunk)
    return 1


def skip(f, n):
    while n:
        chunk = f.read(min(CHUNK, n))
        if not chunk:
            raise Malformed("unexpected end of package")
        n -= len(chunk)


def untar(src, dest):
    count = 0
    stream = Stream(src)
    with tarfile.open(fileobj=stream, mode="r|") as tar:
        for member in tar:
            if member.isreg():
                count += write_file(dest, member.name, tar.extractfile(member), member.size)
    stream.finish()
    if stream.tail != bytes(1024):
        raise Malformed("tar archive is cut short")
    return count


def extract_deb(f, dest):
    if f.read(8) != b"!<arch>\n":
        raise Malformed("not a .deb")
    count, data = 0, False
    while True:
        header = f.read(60)
        if not header:
            if not data:
                raise Malformed("no data.tar member")
            return count
        if len(header) != 60 or header[58:60] != b"`\n":
            raise Malformed("bad ar member header")
        name = header[:16].decode("ascii", "replace").strip().rstrip("/")
        size = int(header[48:58].decode("ascii").strip())
        member = Bounded(f, size)
        if name.startswith("data.tar"):
            count += untar(member, os.path.join(dest, "data"))
            data = True
        elif name.startswith("control.tar"):
            count += untar(member, os.path.join(dest, "control"))
        skip(member, member.left)
        if size % 2:
            f.read(1)


def rpm_header(f):
    """Reads one rpm header structure and returns its bytes."""
    intro = read_exact(f, 16)
    if intro[:3] != b"\x8e\xad\xe8":
        raise Malformed("bad rpm header")
    nindex, hsize = struct.unpack(">II", intro[8:16])
    return intro + read_exact(f, nindex * 16 + hsize)


def extract_rpm(f, dest):
    if read_exact(f, 96)[:4] != b"\xed\xab\xee\xdb":
        raise Malformed("not an .rpm")
    signature = rpm_header(f)
    read_exact(f, -len(signature) % 8)
    header = rpm_header(f)
    with open(os.path.join(dest, "rpm-header"), "wb") as out:
        out.write(header)
    count = 1
    data = os.path.join(dest, "data")
    cpio = Stream(f)
    while True:
        h = read_exact(cpio, 110)
        if h[:6] not in (b"070701", b"070702"):
            raise Malformed("unsupported rpm payload")
        fields = [int(h[6 + 8 * i : 14 + 8 * i], 16) for i in range(13)]
        mode, size, namesize = fields[1], fields[6], fields[11]
        name = read_exact(cpio, namesize).rstrip(b"\0").decode("utf-8", "replace")
        read_exact(cpio, -(110 + namesize) % 4)
        if name == "TRAILER!!!":
            cpio.finish()
            return count
        if mode & 0o170000 == 0o100000:
            count += write_file(data, name, cpio, size)
        else:
            skip(cpio, size)
        read_exact(cpio, -size % 4)


def main():
    if len(sys.argv) != 3:
        sys.stderr.write(__doc__)
        return 2
    package, dest = sys.argv[1], os.path.realpath(sys.argv[2])
    try:
        os.makedirs(dest, exist_ok=True)
        with open(package, "rb") as f:
            magic = f.read(8)
            f.seek(0)
            if magic == b"!<arch>\n":
                count = extract_deb(f, dest)
            elif magic[:4] == b"\xed\xab\xee\xdb":
                count = extract_rpm(f, dest)
            else:
                raise Malformed("neither a .deb nor an .rpm")
    except (Malformed, OSError, EOFError, ValueError, tarfile.TarError, lzma.LZMAError, zlib.error) as e:
        sys.stderr.write("cannot unpack package: %s\n" % e)
        return 3
    print(count)
    return 0


if __name__ == "__main__":
    sys.exit(main())
