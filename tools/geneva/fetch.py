"""Fetch the pinned geneva_c release archive and cache one verified ELF payload.

Downloads run only on build machines. The archive checksum, ELF class, endianness
and machine are pinned in this file; the "latest" API is never consulted. The
verified tar.gz is cached next to the payload directory under its pinned digest,
and the staged geneva binary is published atomically so a failure never leaves
a partial payload.
"""

import argparse
import hashlib
import io
import os
from pathlib import Path
import tarfile
import tempfile
import urllib.error
import urllib.request

VERSION = '2.0.5'
UPSTREAM = 'avatarDD/geneva_c'
# Pinned from the release metadata at
# https://api.github.com/repos/avatarDD/geneva_c/releases/latest for tag v2.0.5.
# Any new version requires new explicit pins here. Keys are Go GOARCH names;
# the payload directory uses the same name.
RELEASES = {
    'amd64': ('x86_64', 'a1ac85a27fbe5cc5b06c077fbca079a7bc57fafcae77c43e3f69617b1329146d'),
    '386': ('x86', 'dab8fbebc6e5c38dfafc345ef81ba83093bf6fbccd189a8f794b39bc393ab134'),
    'arm': ('armv5', 'f4a5183dba16adced25dac7c667bea7ed7d8da243c951135301ad2988533e47a'),
    'arm64': ('aarch64', 'f2c34a6f1079ce9f9d4e31e96bc67daba7606d9d0764ed786417d19cd8659efa'),
    'mipsle': ('mipsel', '9a927a3095b3eb746725927460ac5788b40d015cd2e5ee46af16da7e4515598e'),
    'mips': ('mips', '9316b01c833d995b5d9b8e97d0c597c342ce9de65f0fba55955e88a22476e0e4'),
}
# Upstream-style spellings accepted as arguments; payloads always stage under
# the Go GOARCH name (arm, mips), never armv5/mipsbe.
ALIASES = {'armv5': 'arm', 'mipsbe': 'mips'}
# EI_CLASS, EI_DATA, e_machine, mirroring tools/packages/build.py: the 386
# target is (1, 1, 3) and MIPS byte orders must never be exchanged.
ELF = {'amd64': (2, 1, 62), '386': (1, 1, 3), 'arm': (1, 1, 40),
       'arm64': (2, 1, 183), 'mipsle': (1, 1, 8), 'mips': (1, 2, 8)}
CACHE_DIRNAME = 'geneva-2.0.5-cache'


def _release(arch):
    """Return the pinned (upstream name, sha256) for a GOARCH or alias."""
    canonical = ALIASES.get(arch, arch)
    if canonical not in RELEASES:
        raise ValueError(f'unsupported architecture: {arch}')
    return canonical, RELEASES[canonical]


def _url(upstream):
    return ('https://github.com/{repo}/releases/download/v{version}/'
            'geneva-{version}-linux-{upstream}.tar.gz'
            ).format(repo=UPSTREAM, version=VERSION, upstream=upstream)


def _fetch(arch):
    """Download the pinned archive and verify its digest on the final body.

    GitHub release downloads redirect (302) to release-assets.githubusercontent.com;
    following redirects is safe because the pinned digest is checked afterwards.
    """
    canonical, (upstream, digest) = _release(arch)
    request = urllib.request.Request(
        _url(upstream), headers={'User-Agent': 'poxui-geneva-fetch',
                                 'Accept': 'application/octet-stream'})
    try:
        with urllib.request.urlopen(request, timeout=120) as response:
            body = response.read()
    except urllib.error.HTTPError as exc:
        raise RuntimeError(f'download failed for {canonical}: HTTP {exc.code}') from None
    except urllib.error.URLError as exc:
        raise RuntimeError(f'download failed for {canonical}: {exc.reason}') from None
    got = hashlib.sha256(body).hexdigest()
    if got != digest:
        raise RuntimeError(f'sha256 mismatch for {canonical} archive: {got}')
    return body


def _verify_elf(payload, arch):
    header = payload[:20]
    if len(header) < 20 or header[:4] != b'\x7fELF':
        raise ValueError('not an ELF executable')
    machine = int.from_bytes(header[18:20], 'little' if header[5] == 1 else 'big')
    if (header[4], header[5], machine) != ELF[arch]:
        raise ValueError(f'wrong ELF architecture for {arch}')


def _extract(archive, arch):
    """Return the single regular executable geneva file from the archive.

    The release also contains two init scripts called geneva. Never stage
    either of them, or accept a second ELF under the same basename.
    """
    canonical, (upstream, _digest) = _release(arch)
    prefix = f'geneva-{VERSION}-linux-{upstream}'
    expected = f'{prefix}/geneva'
    scripts = {f'{prefix}/packaging/{service}/geneva' for service in ('openrc', 'sysv')}
    payload = None
    with tarfile.open(fileobj=io.BytesIO(archive)) as tar:
        for member in tar:
            if member.isdir() or member.name.rpartition('/')[2] != 'geneva':
                continue
            if member.name in scripts and member.isfile() and tar.extractfile(member).read(2) == b'#!':
                scripts.remove(member.name)
                continue
            if member.name != expected or not member.isfile():
                raise ValueError(f'unexpected geneva member: {member.name}')
            # The archive also ships LICENSE, README and packaging files;
            # none of them may be staged.
            if not member.mode & 0o111:
                raise ValueError(f'geneva binary is not executable: {member.name}')
            if payload is not None:
                raise ValueError('duplicate geneva binary in archive')
            payload = tar.extractfile(member).read()
    if payload is None:
        raise ValueError(f'archive has no geneva binary for {upstream}')
    _verify_elf(payload, canonical)
    return payload


def _stage(payload_dir, arch, binary):
    """Publish the payload atomically; keep any existing payload on failure."""
    target = payload_dir / arch / 'geneva'
    target.parent.mkdir(parents=True, exist_ok=True)
    if not target.is_symlink() and target.is_file() and target.read_bytes() == binary:
        return
    fd, temp = tempfile.mkstemp(prefix='.geneva-', dir=target.parent)
    try:
        with os.fdopen(fd, 'wb') as dst:
            dst.write(binary)
        if os.name == 'nt':
            if target.is_file() and not target.is_symlink():
                target.chmod(0o600)
        else:
            os.chmod(temp, 0o500)
        os.replace(temp, target)
    except BaseException:
        try:
            os.unlink(temp)
        except OSError:
            pass
        raise


def _cache_path(payload_dir, arch):
    canonical, (upstream, digest) = _release(arch)
    return payload_dir / CACHE_DIRNAME / f'geneva-{VERSION}-linux-{upstream}-{digest}.tar.gz'


def _cached(payload_dir, arch):
    """Return cached archive bytes only when they still match the pinned digest."""
    canonical, (_upstream, digest) = _release(arch)
    path = _cache_path(payload_dir, arch)
    if not path.is_file():
        return None
    body = path.read_bytes()
    if hashlib.sha256(body).hexdigest() != digest:
        return None  # tampered or truncated cache entry: re-download below
    return body


def _cache(payload_dir, arch, archive):
    """Cache the verified tar.gz itself so a later run never re-downloads it."""
    path = _cache_path(payload_dir, arch)
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, temp = tempfile.mkstemp(prefix='.geneva-', dir=path.parent)
    try:
        with os.fdopen(fd, 'wb') as dst:
            dst.write(archive)
        if os.name != 'nt':
            os.chmod(temp, 0o444)
        os.replace(temp, path)
    except BaseException:
        try:
            os.unlink(temp)
        except OSError:
            pass
        raise


def fetch(arch, repo_root):
    """Ensure payload_dir/<GOARCH>/geneva holds the verified upstream binary."""
    canonical, (_upstream, _digest) = _release(arch)
    payload_dir = Path(repo_root) / 'internal' / 'geneva' / 'payload'
    archive = _cached(payload_dir, canonical)
    if archive is None:
        archive = _fetch(canonical)
        _cache(payload_dir, canonical, archive)
    payload = _extract(archive, canonical)  # raises before staging on any anomaly
    _stage(payload_dir, canonical, payload)
    return payload_dir / canonical / 'geneva'


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('arch', help='target GOARCH: amd64, 386, arm, arm64, mipsle, mips '
                                     '(armv5/mipsbe accepted as aliases)')
    parser.add_argument('--repo', default='.', help='repository root containing internal/geneva')
    args = parser.parse_args()
    print(fetch(args.arch, args.repo))
