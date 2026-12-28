"""Exercise the pinned geneva_c loader against synthetic archives and ELF fixtures."""

import hashlib
import io
import os
from pathlib import Path
import stat
import sys
import tarfile
import tempfile
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'tools' / 'geneva'))

import fetch  # noqa: E402

SEED_ARCHIVE = ROOT / '.agents-work' / 'geneva-x86_64.tar.gz'


def elf(arch='amd64', data=b'\xf3\x0f\x1e\xfa', machine=None):
    """Build a minimal 64-byte ELF header for an architecture, optionally corrupt."""
    cls, endian, mach = fetch.ELF[arch]
    if machine is not None:
        mach = machine
    header = bytearray(b'\x7fELF')
    header += bytes([cls, 1 if endian == 1 else 2, 1, 0]) + b'\x00' * 8
    header += b'\x00' * 2 + mach.to_bytes(2, 'little' if endian == 1 else 'big')
    header += b'\x00' * (64 - len(header))
    return bytes(header) + data


class LoaderTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.payload = self.root / 'internal' / 'geneva' / 'payload'

    def archive(self, members):
        """members: list of (name, bytes, mode); builds a tar.gz in memory."""
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode='w:gz') as tar:
            for name, data, mode in members:
                info = tarfile.TarInfo(name)
                info.size = len(data)
                info.mode = mode
                tar.addfile(info, io.BytesIO(data))
        return buf.getvalue()

    def cache_path(self, arch):
        canonical, (upstream, digest) = fetch._release(arch)
        return (self.payload / fetch.CACHE_DIRNAME /
                f'geneva-{fetch.VERSION}-linux-{upstream}-{digest}.tar.gz')

    def test_fetch_amd64_writes_staged_payload_and_cache(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-x86_64/geneva', elf('amd64'), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive) as mocked:
            path = fetch.fetch('amd64', self.root)
        mocked.assert_called_once_with('amd64')
        self.assertEqual(path, self.payload / 'amd64' / 'geneva')
        self.assertEqual(path.read_bytes(), elf('amd64'))
        self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o500)
        cache = self.payload / fetch.CACHE_DIRNAME
        self.assertEqual(len(list(cache.iterdir())), 1)

    def test_second_fetch_reuses_cache_without_download(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-x86_64/geneva', elf('amd64'), 0o755)])
        pin = ('x86_64', hashlib.sha256(archive).hexdigest())
        with mock.patch.dict(fetch.RELEASES, amd64=pin), mock.patch.object(fetch, '_fetch', return_value=archive) as mocked:
            fetch.fetch('amd64', self.root)
            path = fetch.fetch('amd64', self.root)
        self.assertEqual(mocked.call_count, 1)
        self.assertEqual(path.read_bytes(), elf('amd64'))

    def test_tampered_cache_entry_triggers_redownload(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-x86_64/geneva', elf('amd64'), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            fetch.fetch('amd64', self.root)
        self.cache_path('amd64').chmod(0o600)
        self.cache_path('amd64').write_bytes(b'tampered')
        with mock.patch.object(fetch, '_fetch', return_value=archive) as mocked:
            path = fetch.fetch('amd64', self.root)
        mocked.assert_called_once_with('amd64')
        self.assertEqual(path.read_bytes(), elf('amd64'))

    def test_arm_stages_under_go_dir_arm(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-armv5/geneva', elf('arm'), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive) as mocked:
            path = fetch.fetch('arm', self.root)
        mocked.assert_called_once_with('arm')
        self.assertEqual(path, self.payload / 'arm' / 'geneva')
        self.assertEqual(path.read_bytes(), elf('arm'))

    def test_armv5_alias_stages_under_arm(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-armv5/geneva', elf('arm'), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            path = fetch.fetch('armv5', self.root)
        self.assertEqual(path, self.payload / 'arm' / 'geneva')

    def test_mips_stages_under_go_dir_mips(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-mips/geneva', elf('mips'), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive) as mocked:
            path = fetch.fetch('mips', self.root)
        mocked.assert_called_once_with('mips')
        self.assertEqual(path, self.payload / 'mips' / 'geneva')

    def test_mipsbe_alias_stages_under_mips(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-mips/geneva', elf('mips'), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            path = fetch.fetch('mipsbe', self.root)
        self.assertEqual(path, self.payload / 'mips' / 'geneva')

    def test_unsupported_architecture_raises(self):
        with self.assertRaises(ValueError):
            fetch.fetch('riscv64', self.root)
        self.assertFalse(self.payload.exists())

    def test_sha_mismatch_never_stages_payload(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-x86_64/geneva', elf('amd64'), 0o755)])
        with mock.patch.object(fetch.urllib.request, 'urlopen') as urlopen:
            urlopen.return_value.__enter__.return_value.read.return_value = b'corrupted'
            with self.assertRaises(RuntimeError):
                fetch.fetch('amd64', self.root)
        self.assertFalse((self.payload / 'amd64' / 'geneva').exists())
        self.assertFalse(self.payload.exists() and any(self.payload.iterdir()))

    def test_wrong_elf_machine_never_stages_payload(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-x86_64/geneva',
            elf('amd64', machine=fetch.ELF['386'][2]), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            with self.assertRaises(ValueError):
                fetch.fetch('amd64', self.root)
        self.assertFalse((self.payload / 'amd64' / 'geneva').exists())
        self.assertFalse((self.payload / 'amd64').exists())

    def test_swapped_mips_byte_order_rejected(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-mipsel/geneva',
            elf('mips'), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            with self.assertRaises(ValueError):
                fetch.fetch('mipsle', self.root)
        self.assertFalse((self.payload / 'mipsle' / 'geneva').exists())

    def test_symlink_geneva_member_rejected(self):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode='w:gz') as tar:
            info = tarfile.TarInfo(f'geneva-{fetch.VERSION}-linux-x86_64/geneva')
            info.type = tarfile.SYMTYPE
            info.linkname = '/etc/shadow'
            tar.addfile(info)
        with mock.patch.object(fetch, '_fetch', return_value=buf.getvalue()):
            with self.assertRaises(ValueError):
                fetch.fetch('amd64', self.root)
        self.assertFalse((self.payload / 'amd64' / 'geneva').exists())

    def test_duplicate_geneva_basename_rejected(self):
        archive = self.archive([
            (f'geneva-{fetch.VERSION}-linux-x86_64/geneva', elf('amd64'), 0o755),
            ('stray/geneva', elf('amd64'), 0o755),
        ])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            with self.assertRaises(ValueError):
                fetch.fetch('amd64', self.root)
        self.assertFalse((self.payload / 'amd64' / 'geneva').exists())

    def test_missing_binary_rejected(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-x86_64/README.md', b'readme', 0o644)])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            with self.assertRaises(ValueError):
                fetch.fetch('amd64', self.root)
        self.assertFalse((self.payload / 'amd64' / 'geneva').exists())

    def test_non_executable_member_rejected(self):
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-x86_64/geneva', elf('amd64'), 0o644)])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            with self.assertRaises(ValueError):
                fetch.fetch('amd64', self.root)
        self.assertFalse((self.payload / 'amd64' / 'geneva').exists())

    def test_existing_payload_preserved_on_failure(self):
        self.payload.mkdir(parents=True)
        good = self.payload / 'amd64' / 'geneva'
        good.parent.mkdir()
        good.write_bytes(elf('amd64'))
        good.chmod(0o500)
        archive = self.archive([(
            f'geneva-{fetch.VERSION}-linux-x86_64/geneva',
            elf('amd64', machine=fetch.ELF['386'][2]), 0o755)])
        with mock.patch.object(fetch, '_fetch', return_value=archive):
            with self.assertRaises(ValueError):
                fetch.fetch('amd64', self.root)
        self.assertEqual(good.read_bytes(), elf('amd64'))

    def test_386_machine_pin(self):
        self.assertEqual(fetch.ELF['386'], (1, 1, 3))

    def test_url_uses_pinned_tag_and_upstream(self):
        self.assertEqual(
            fetch._url('x86_64'),
            'https://github.com/avatarDD/geneva_c/releases/download/'
            'v2.0.5/geneva-2.0.5-linux-x86_64.tar.gz')

    def test_real_amd64_archive_matches_pin(self):
        """Seed from the local verified archive when present; otherwise download once."""
        if SEED_ARCHIVE.is_file():
            archive = SEED_ARCHIVE.read_bytes()
            self.assertEqual(
                hashlib.sha256(archive).hexdigest(), fetch.RELEASES['amd64'][1])
        else:
            try:
                archive = fetch._fetch('amd64')
            except (OSError, RuntimeError) as exc:
                self.skipTest(f'network unavailable: {exc}')
        payload = fetch._extract(archive, 'amd64')
        self.assertEqual(payload[:4], b'\x7fELF')
        self.assertEqual(
            int.from_bytes(payload[18:20], 'little' if payload[5] == 1 else 'big'),
            fetch.ELF['amd64'][2])
        self.assertGreater(len(payload), 100_000)


if __name__ == '__main__':
    unittest.main()
