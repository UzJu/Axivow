"""Add compiled fixture binaries to a checksum-verified Alpine minirootfs."""
from io import BytesIO
from pathlib import Path
import sys
import tarfile

root = Path(sys.argv[1])
source = root / 'alpine-minirootfs-3.22.8-x86_64.tar.gz'
config = b'[automount]\nenabled=false\nmountFsTab=false\n[interop]\nenabled=false\nappendWindowsPath=false\n'
with tarfile.open(source, 'r:gz') as archive, tarfile.open(root / 'guest-console-rootfs.tar', 'w') as target:
    for member in archive:
        if member.name.removeprefix('./') != 'etc/wsl.conf':
            target.addfile(member, archive.extractfile(member) if member.isfile() else None)
    member = tarfile.TarInfo('etc/wsl.conf')
    member.size = len(config)
    member.mode = 0o644
    target.addfile(member, BytesIO(config))
    for name in ('axivow-agent', 'guest-console'):
        member = target.gettarinfo(str(root / name), f'axivow-console-fixture/{name}')
        member.mode = 0o755
        with (root / name).open('rb') as binary:
            target.addfile(member, binary)
